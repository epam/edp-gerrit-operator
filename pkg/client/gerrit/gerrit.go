package gerrit

import (
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"strings"
	"time"

	"github.com/pkg/errors"
	"gopkg.in/resty.v1"
	ctrl "sigs.k8s.io/controller-runtime"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
)

const (
	acceptHeader    = "Accept"
	applicationJson = "application/json"
	minBodyLength   = 5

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
