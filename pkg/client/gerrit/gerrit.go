package gerrit

import (
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/errors"
	"gopkg.in/resty.v1"
	ctrl "sigs.k8s.io/controller-runtime"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	acceptHeader    = "Accept"
	applicationJson = "application/json"
	path            = "/bin/sh"
	minBodyLength   = 5
	containerFlag   = "-c"

	// passwordTokenID is the ID of the authentication token that holds the password of an account.
	passwordTokenID = "default"

	requestTimeout = 60 * time.Second
)

var log = ctrl.Log.WithName("client_gerrit")

// UnauthorizedError is a login that Gerrit refused.
type UnauthorizedError string

func (e UnauthorizedError) Error() string {
	return string(e)
}

func IsErrUnauthorized(err error) bool {
	var unauthorizedError UnauthorizedError
	return errors.As(err, &unauthorizedError)
}

type Client struct {
	instance *gerritApi.Gerrit // TODO: remove this
	resty    *resty.Client
}

func NewClient(instance *gerritApi.Gerrit, restyClient *resty.Client) Client {
	return Client{
		instance: instance,
		resty: restyClient.SetHeaders(map[string]string{
			acceptHeader: applicationJson,
		}),
	}
}

// InitNewRestClient performs initialization of Gerrit connection.
func (gc *Client) InitNewRestClient(instance *gerritApi.Gerrit, url, user, password string) error {
	gc.resty = newRestyClient(url, user, password)
	gc.instance = instance

	return nil
}

func newRestyClient(url, user, password string) *resty.Client {
	return resty.New().SetHostURL(url).SetBasicAuth(user, password).SetDisableWarn(true).SetTimeout(requestTimeout)
}

// Gerrit decodes a raw plus sign in a path as a space.
func escapeName(name string) string {
	return strings.ReplaceAll(neturl.QueryEscape(name), "+", "%20")
}

// CheckCredentials checks whether provided creds are correct.
func (gc *Client) CheckCredentials() (int, error) {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Get("config/server/summary")
	if err != nil {
		return 0, errors.Wrapf(err, "Unable to verify Gerrit credentials")
	}

	return resp.StatusCode(), nil
}

func (gc *Client) GroupExists(groupName string) (bool, error) {
	log.Info("checking group...", "group name", groupName)

	uuid, err := gc.getGroupUuid(groupName)
	if err != nil {
		return false, errors.Wrapf(err, "Unable to get Gerrit group uuid")
	}

	return uuid != "", nil
}

// GetUser checks gerrit user.
func (gc *Client) GetUser(username string) (*int, error) {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Get("accounts/" + escapeName(username))
	if err != nil {
		return nil, errors.Wrapf(err, "Unable to get Gerrit user")
	}

	status := resp.StatusCode()

	return &status, nil
}

func (*Client) InitAdminUser(instance *gerritApi.Gerrit, k8sService platform.PlatformService, gerritScriptsPath, podName string) error {
	addInitialAdminUserScript, err := os.ReadFile(filepath.FromSlash(fmt.Sprintf("%v/add-initial-admin-user.sh", gerritScriptsPath)))
	if err != nil {
		return errors.Wrapf(err, "Failed to read add-initial-admin-user.sh script")
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{path, containerFlag, "mkdir -p /tmp/scripts && touch /tmp/scripts/add-initial-admin-user.sh && chmod +x /tmp/scripts/add-initial-admin-user.sh"})
	if err != nil {
		return errors.Wrapf(err, "Failed to create add-initial-admin-user.sh script inside gerrit pod")
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{path, containerFlag, fmt.Sprintf("echo \"%v\" > /tmp/scripts/add-initial-admin-user.sh", string(addInitialAdminUserScript))})
	if err != nil {
		return errors.Wrapf(err, "Failed to add content to add-initial-admin-user.sh script inside gerrit pod")
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{path, containerFlag, "sh /tmp/scripts/add-initial-admin-user.sh"})
	if err != nil {
		return errors.Wrapf(err, "Failed to execute add-initial-admin-user.sh script inside gerrit pod")
	}

	return nil
}

// ReplacePassword logs in with currentPassword and stores newPassword as the authentication token of the user.
// Gerrit refuses currentPassword after that. A refused login gives an UnauthorizedError.
func (*Client) ReplacePassword(url, username, currentPassword, newPassword string) error {
	// Gerrit makes a random token from an empty value.
	if newPassword == "" {
		return errors.Errorf("the new password of user %s is empty", username)
	}

	cl := NewClient(nil, newRestyClient(url, username, currentPassword))

	status, err := cl.CheckCredentials()
	if err != nil {
		return err
	}

	if status == http.StatusUnauthorized {
		return UnauthorizedError(fmt.Sprintf("Gerrit refused the login of user %s: status %d", username, status))
	}

	if status != http.StatusOK {
		return errors.Errorf("failed to log in to Gerrit as user %s: status %d", username, status)
	}

	resp, err := cl.resty.R().
		SetHeader(contentType, applicationJson).
		SetBody(passwordToken(newPassword)).
		Put("accounts/self/tokens/" + passwordTokenID)

	return errors.Wrapf(checkCreated(resp, err), "failed to set the token of user %s", username)
}

// checkCreated puts only the status of the answer into the error: the answer can hold the token.
func checkCreated(resp *resty.Response, err error) error {
	if err != nil {
		return err
	}

	if resp.StatusCode() != http.StatusCreated {
		return errors.Errorf("status %d", resp.StatusCode())
	}

	return nil
}

// passwordToken is the token input that makes password the password of an account.
func passwordToken(password string) map[string]string {
	return map[string]string{
		"id":    passwordTokenID,
		"token": password,
	}
}

// CreateUser makes the account with password as its authentication token. It does not change an account that exists.
func (gc *Client) CreateUser(username, password, fullName string) error {
	log.Info("creating user", "name", username)

	userStatus, err := gc.GetUser(username)
	if err != nil {
		return errors.Wrapf(err, "Getting %v user failed", username)
	}

	if *userStatus == http.StatusOK {
		return nil
	}

	if *userStatus != http.StatusNotFound {
		return errors.Errorf("Getting %v user failed: status %d", username, *userStatus)
	}

	// Gerrit makes a random token from an empty value.
	if password == "" {
		return errors.Errorf("the password of user %s is empty", username)
	}

	resp, err := gc.resty.R().
		SetHeader(contentType, applicationJson).
		SetBody(map[string]interface{}{
			"name":   fullName,
			"tokens": []map[string]string{passwordToken(password)},
		}).
		Put("accounts/" + escapeName(username))

	return errors.Wrapf(checkCreated(resp, err), "Creating %v user failed", username)
}

func (gc *Client) AddUserToGroups(userName string, groupNames []string) error {
	for _, group := range groupNames {
		exists, err := gc.GroupExists(group)
		if err != nil {
			return err
		}

		if !exists {
			log.Info(fmt.Sprintf("Group %v not found in Gerrit", group))
			continue
		}

		if _, err = gc.AddUserToGroup(group, userName); err != nil {
			return errors.Wrapf(err, "Failed to add user %v to group %v", userName, group)
		}
	}

	return nil
}

// getGroupUuid returns an empty UUID for a group that Gerrit does not have.
func (gc *Client) getGroupUuid(groupName string) (string, error) {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Get("groups/" + escapeName(groupName))
	if err != nil {
		return "", errors.Wrapf(err, "failed to get Gerrit group %s", groupName)
	}

	if resp.StatusCode() == http.StatusNotFound {
		return "", nil
	}

	if resp.StatusCode() != http.StatusOK {
		return "", errors.Errorf("failed to get Gerrit group %s: status %d, body: %s",
			groupName, resp.StatusCode(), resp.String())
	}

	var group Group
	if err = decodeGerritResponse(resp.String(), &group); err != nil {
		return "", errors.Wrapf(err, "failed to read Gerrit group %s", groupName)
	}

	// The ID in the answer is URL encoded. The groups file of All-Projects needs the plain UUID.
	uuid, err := neturl.PathUnescape(group.ID)
	if err != nil {
		return "", errors.Wrapf(err, "failed to decode the ID of Gerrit group %s", groupName)
	}

	if uuid == "" {
		return "", errors.Errorf("Gerrit group %s has no ID", groupName)
	}

	return uuid, nil
}

func (gc *Client) InitAllProjects(instance *gerritApi.Gerrit, k8sService platform.PlatformService,
	gerritScriptsPath string, podName string,
) error {
	initAllProjectsScript, err := os.ReadFile(filepath.FromSlash(fmt.Sprintf("%v/init-all-projects.sh", gerritScriptsPath)))
	if err != nil {
		return errors.Wrapf(err, "Failed to read init-all-projects.sh script")
	}

	gerritConfig, err := os.ReadFile(filepath.FromSlash(fmt.Sprintf("%v/../gerrit.config", gerritScriptsPath)))
	if err != nil {
		return errors.Wrapf(err, "Failed to read gerrit.config")
	}

	// The order is the order of the script arguments.
	groupNames := []string{
		spec.GerritCIToolsGroupName,
		spec.GerritProjectBootstrappersGroupName,
		spec.GerritProjectDevelopersGroupName,
		spec.GerritReadOnlyGroupName,
	}
	scriptArgs := []interface{}{string(gerritConfig)}

	for _, groupName := range groupNames {
		uuid, uuidErr := gc.getGroupUuid(groupName)
		if uuidErr != nil {
			return errors.Wrapf(uuidErr, "Failed to get %s group ID", groupName)
		}

		if uuid == "" {
			return errors.Errorf("group %s is not in Gerrit", groupName)
		}

		scriptArgs = append(scriptArgs, uuid)
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{path, containerFlag, "mkdir -p /tmp/scripts && touch /tmp/scripts/init-all-projects.sh && chmod +x /tmp/scripts/init-all-projects.sh"})
	if err != nil {
		return errors.Wrapf(err, "Failed to create init-all-projects.sh script inside gerrit pod")
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{path, containerFlag, fmt.Sprintf("echo \"%v\" > /tmp/scripts/init-all-projects.sh", string(initAllProjectsScript))})
	if err != nil {
		return errors.Wrapf(err, "Failed to add content to init-all-projects.sh script inside gerrit pod")
	}

	_, _, err = k8sService.ExecInPod(instance.Namespace, podName,
		[]string{
			path, containerFlag,
			fmt.Sprintf("sh /tmp/scripts/init-all-projects.sh \"%v\" \"%v\" \"%v\" \"%v\" \"%v\"", scriptArgs...),
		})
	if err != nil {
		return errors.Wrapf(err, "Failed to execute init-all-projects.sh script inside gerrit pod")
	}

	// The script pushes refs/meta/config straight into the bare All-Projects repository on the
	// pod filesystem, bypassing Gerrit's receive path. The running daemon therefore keeps serving
	// the ACL it loaded at start-up until its project cache happens to re-read the ref, and until
	// then edp-ci has no push permission - branch creation is rejected with
	// "Unable to resolve object ... or get update permission to create new commit objects".
	if err = gc.flushCaches(); err != nil {
		return err
	}

	return nil
}

// flushCaches makes Gerrit drop its in-memory caches so that configuration written directly to
// the site repositories takes effect immediately.
func (gc *Client) flushCaches() error {
	resp, err := gc.resty.R().
		SetHeader(contentType, applicationJson).
		SetBody(map[string]string{"operation": "FLUSH_ALL"}).
		Post("config/server/caches/")

	return errors.Wrap(parseRestyResponse(resp, err), "Failed to flush Gerrit caches")
}

func decodeGerritResponse(body string, v interface{}) error {
	if len(body) < minBodyLength {
		return errors.New("wrong gerrit body format")
	}
	// gerrit has prefix )]}' in all responses so we need to truncate it
	if err := json.Unmarshal([]byte(body[minBodyLength:]), v); err != nil {
		return errors.Wrap(err, "unable to decode gerrit response")
	}

	return nil
}
