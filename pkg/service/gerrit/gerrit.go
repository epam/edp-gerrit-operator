package gerrit

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dchest/uniuri"
	"github.com/pkg/errors"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/helpers"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
	platformHelper "github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/helper"
)

var log = ctrl.Log.WithName("service_gerrit")

const (
	user     = "user"
	password = "password"

	secretTypeLabel      = "app.edp.epam.com/secret-type"
	secretTypeRepository = "repository"

	secretKeyUsername     = "username"
	secretKeyToken        = "token"
	secretKeyWebhookToken = "secretString"
)

// Interface expresses behavior of the Gerrit EDP Component.
type Interface interface {
	IsDeploymentReady(instance *gerritApi.Gerrit) (bool, error)
	Configure(ctx context.Context, instance *gerritApi.Gerrit) error
	ExposeConfiguration(ctx context.Context, instance *gerritApi.Gerrit) (*gerritApi.Gerrit, error)
	GetRestClient(gerritInstance *gerritApi.Gerrit) (gerritClient.ClientInterface, error)
	GetGitClient(ctx context.Context, child Child, workDir string) (*git.Client, error)
}

type UserNotFoundError string

func (e UserNotFoundError) Error() string {
	return string(e)
}

func IsErrUserNotFound(err error) bool {
	var notFoundError UserNotFoundError
	return errors.As(err, &notFoundError)
}

type gerritGroup struct {
	name        string
	description string
}

func defaultGroups() []gerritGroup {
	return []gerritGroup{
		{name: spec.GerritCIToolsGroupName, description: spec.GerritCIToolsGroupDescription},
		{name: spec.GerritProjectBootstrappersGroupName, description: spec.GerritProjectBootstrappersGroupDescription},
		{name: spec.GerritProjectDevelopersGroupName, description: spec.GerritProjectDevelopersGroupNameDescription},
		{name: spec.GerritReadOnlyGroupName},
	}
}

// ComponentService implements gerrit.Interface.
type ComponentService struct {
	// Providing Gerrit EDP component implementation through the interface (platform abstract)
	PlatformService      platform.PlatformService
	client               client.Client
	k8sScheme            *runtime.Scheme
	gerritClient         gerritClient.ClientInterface
	runningInClusterFunc func() bool
}

// NewComponentService returns a new instance of a gerrit.Service type.
func NewComponentService(ps platform.PlatformService, kc client.Client, ks *runtime.Scheme) Interface {
	return ComponentService{
		PlatformService:      ps,
		client:               kc,
		k8sScheme:            ks,
		runningInClusterFunc: platformHelper.RunningInCluster,
		gerritClient:         &gerritClient.Client{},
	}
}

func (s ComponentService) runningInCluster() bool {
	if s.runningInClusterFunc != nil {
		return s.runningInClusterFunc()
	}

	return false
}

// IsDeploymentReady check if DC for Gerrit is ready.
func (s ComponentService) IsDeploymentReady(instance *gerritApi.Gerrit) (bool, error) {
	isReady, err := s.PlatformService.IsDeploymentReady(instance)
	if err != nil {
		return false, fmt.Errorf("failed to check readiness of Gerrit deployment %q: %w", instance.Name, err)
	}

	return isReady, nil
}

// Configure contains logic related to self configuration of the Gerrit EDP Component.
func (s ComponentService) Configure(ctx context.Context, instance *gerritApi.Gerrit) error {
	executableFilePath, err := platformHelper.GetExecutableFilePath()
	if err != nil {
		return errors.Wrap(err, "unable to get executable file path")
	}

	gerritScriptsPath := platformHelper.LocalScriptsRelativePath
	if !s.runningInCluster() {
		gerritScriptsPath = filepath.FromSlash(fmt.Sprintf("%v/../%v/%v", executableFilePath, platformHelper.LocalConfigsRelativePath, platformHelper.DefaultScriptsDirectory))
	}

	adminSecretName := formatSecretName(instance.Name, spec.GerritAdminSecretPostfix)

	err = s.PlatformService.CreateSecret(
		instance,
		adminSecretName,
		map[string][]byte{
			user:     []byte(spec.GerritDefaultAdminUser),
			password: []byte(uniuri.New()),
		},
		map[string]string{},
	)
	if err != nil {
		return errors.Wrapf(err, "failed to create admin Secret %s for Gerrit", adminSecretName)
	}

	gerritApiUrl, err := s.getGerritRestApiUrl(instance)
	if err != nil {
		return errors.Wrapf(err, "failed to get Gerrit REST API URL %v/%v", instance.Namespace, instance.Name)
	}

	gerritAdminPassword, err := s.getGerritAdminPassword(instance)
	if err != nil {
		return errors.Wrapf(err, "failed to get Gerrit admin password from secret for %s/%s", instance.Namespace, instance.Name)
	}

	podName, err := s.getGerritPodName(instance)
	if err != nil {
		return fmt.Errorf("unable to determine Gerrit pod name: %w", err)
	}

	err = s.gerritClient.InitNewRestClient(instance, gerritApiUrl, spec.GerritDefaultAdminUser, gerritAdminPassword)
	if err != nil {
		return errors.Wrapf(err, "failed to initialize Gerrit REST client for %v/%v", instance.Namespace, instance.Name)
	}

	status, err := s.gerritClient.CheckCredentials()
	if err != nil {
		return fmt.Errorf("failed to check credentials in Gerrit: %w", err)
	}

	if status != http.StatusUnauthorized && status >= http.StatusBadRequest && status <= http.StatusHTTPVersionNotSupported {
		return fmt.Errorf("failed to check credentials in Gerrit: status %d", status)
	}

	err = s.correctSiteOwner(instance.Namespace, podName)
	if err != nil {
		return fmt.Errorf("failed to correct the owner of the Gerrit site: %w", err)
	}

	newGerrit := status == http.StatusUnauthorized
	if newGerrit {
		err = s.bootstrapAdminPassword(instance, gerritApiUrl, gerritAdminPassword, gerritScriptsPath, podName)
		if err != nil {
			return fmt.Errorf("failed to set Gerrit admin password for %s/%s: %w",
				instance.Namespace, instance.Name, err)
		}
	}

	return s.setUpAllProjects(ctx, instance, newGerrit, gerritScriptsPath, podName)
}

func (s ComponentService) setUpAllProjects(
	ctx context.Context,
	instance *gerritApi.Gerrit,
	newGerrit bool,
	gerritScriptsPath, podName string,
) error {
	groups := defaultGroups()
	absent := make([]gerritGroup, 0, len(groups))

	for _, group := range groups {
		exists, err := s.gerritClient.GroupExists(group.name)
		if err != nil {
			return fmt.Errorf("failed to check Gerrit group %q: %w", group.name, err)
		}

		if !exists {
			absent = append(absent, group)
		}
	}

	// A Gerrit with a group after the first one is configured, also when the instance has no state:
	// operators that do not write the state create the groups in the same order.
	// The setup must not run there, because it overwrites project.config.
	configured := slices.ContainsFunc(groups[1:], func(group gerritGroup) bool {
		return !slices.Contains(absent, group)
	})
	if newGerrit {
		// A GerritGroup resource can create some of the groups before the setup starts.
		configured = len(absent) == 0
	}

	runSetup := instance.Status.AllProjectsSetup == gerritApi.AllProjectsSetupPending || !configured

	state := gerritApi.AllProjectsSetupComplete
	if runSetup {
		state = gerritApi.AllProjectsSetupPending
	}

	// A pending state is stored again: the instance comes from the cache, and the lock refuses an outdated one.
	if runSetup || instance.Status.AllProjectsSetup != state {
		err := s.storeAllProjectsSetup(ctx, instance, state, client.MergeFromWithOptimisticLock{})
		if err != nil {
			return err
		}
	}

	if instance.Status.AllProjectsSetup != state {
		err := errors.New("the CRD of Gerrit has no field status.allProjectsSetup: replace the CRD")
		if runSetup {
			// Without a stored state, the next reconcile takes the new groups for a configured Gerrit.
			return err
		}

		log.Error(err, "the state of the All-Projects setup is not stored", "gerrit", instance.Name)
	}

	for _, group := range absent {
		_, err := s.gerritClient.CreateGroup(group.name, group.description, true)
		if err != nil && !gerritClient.IsErrAlreadyExists(err) {
			return fmt.Errorf("failed to create Gerrit group %q: %w", group.name, err)
		}
	}

	if !runSetup {
		return nil
	}

	err := s.gerritClient.InitAllProjects(instance, s.PlatformService, gerritScriptsPath, podName)
	if err != nil {
		return fmt.Errorf("failed to initialize Gerrit All-Projects project: %w", err)
	}

	return s.storeAllProjectsSetup(ctx, instance, gerritApi.AllProjectsSetupComplete)
}

func (s ComponentService) storeAllProjectsSetup(
	ctx context.Context,
	instance *gerritApi.Gerrit,
	state gerritApi.AllProjectsSetupState,
	opts ...client.MergeFromOption,
) error {
	updated := instance.DeepCopy()
	updated.Status.AllProjectsSetup = state

	err := s.client.Status().Patch(ctx, updated, client.MergeFromWithOptions(instance, opts...))
	if err != nil {
		return fmt.Errorf("failed to store the state %q of the All-Projects setup: %w", state, err)
	}

	updated.DeepCopyInto(instance)

	return nil
}

// ExposeConfiguration describes integration points of the Gerrit EDP Component for the other Operators and Components.
func (s ComponentService) ExposeConfiguration(ctx context.Context, instance *gerritApi.Gerrit) (*gerritApi.Gerrit, error) {
	vLog := log.WithValues("gerrit", instance.Name)
	vLog.Info("start exposing configuration")

	err := s.initRestClient(s.gerritClient, instance)
	if err != nil {
		return instance, errors.Wrapf(err, "Failed to init Gerrit REST client")
	}

	stored := instance.DeepCopy()
	ciUserSecretName := formatSecretName(instance.Name, spec.GerritDefaultCiUserSecretPostfix)

	if err = s.PlatformService.CreateSecret(
		instance,
		ciUserSecretName,
		map[string][]byte{
			user:     []byte(spec.GerritDefaultCiUserUser),
			password: []byte(uniuri.New()),
		},
		map[string]string{},
	); err != nil {
		return instance, errors.Wrapf(err, "Failed to create ci user Secret %v for Gerrit", ciUserSecretName)
	}

	ciUserAnnotationKey := helpers.GenerateAnnotationKey(spec.EdpCiUserSuffix)
	s.setAnnotation(instance, ciUserAnnotationKey, ciUserSecretName)

	ciUserCredentials, err := s.PlatformService.GetSecretData(instance.Namespace, ciUserSecretName)
	if err != nil {
		return nil, errors.Wrapf(err, "Failed to get Secret %s for %s/%s", ciUserSecretName,
			instance.Namespace, instance.Name)
	}

	err = s.gerritClient.CreateUser(spec.GerritDefaultCiUserUser, string(ciUserCredentials[password]),
		"EDP CI bot")
	if err != nil {
		return instance, errors.Wrapf(err, "Failed to create ci user %v in Gerrit", spec.GerritDefaultCiUserUser)
	}

	userGroups := map[string][]string{
		spec.GerritDefaultCiUserUser: {spec.GerritProjectBootstrappersGroupName, spec.GerritAdministratorsGroup},
	}

	for _, userValue := range reflect.ValueOf(userGroups).MapKeys() {
		userStrValue := userValue.String()

		err = s.gerritClient.AddUserToGroups(userStrValue, userGroups[userStrValue])
		if err != nil {
			return instance, errors.Wrapf(err, "Failed to add user %v to groups %v", userStrValue, userGroups[userStrValue])
		}
	}

	if err = s.createGitServerSecret(instance, ciUserCredentials[password]); err != nil {
		return instance, err
	}

	err = s.exposeArgoCDConfiguration(ctx, instance)
	if err != nil {
		return nil, err
	}

	// The instance comes from the cache and can be older than the stored one: an update gives a conflict.
	err = s.client.Patch(ctx, instance, client.MergeFrom(stored))
	if err != nil {
		return nil, errors.Wrap(err, "couldn't update annotations")
	}

	return instance, nil
}

// GetRestClient returns a new client with the stored admin password of the instance.
// The controllers do not share a client: the password of an older client can be out of date.
func (s ComponentService) GetRestClient(gerritInstance *gerritApi.Gerrit) (gerritClient.ClientInterface, error) {
	cl := &gerritClient.Client{}

	if err := s.initRestClient(cl, gerritInstance); err != nil {
		return nil, errors.Wrap(err, "unable to init gerrit rest client")
	}

	return cl, nil
}

func (s ComponentService) initRestClient(cl gerritClient.ClientInterface, instance *gerritApi.Gerrit) error {
	vLog := log.WithValues("gerrit", instance.Name)
	vLog.V(1).Info("init rest client")

	gerritAdminPassword, err := s.getGerritAdminPassword(instance)
	if err != nil {
		return errors.Wrapf(err, "Failed to get Gerrit admin password from secret for %s/%s", instance.Namespace, instance.Name)
	}

	gerritApiUrl, err := s.getGerritRestApiUrl(instance)
	if err != nil {
		return errors.Wrapf(err, "Failed to get Gerrit REST API URL %v/%v", instance.Namespace, instance.Name)
	}

	err = cl.InitNewRestClient(instance, gerritApiUrl, spec.GerritDefaultAdminUser, gerritAdminPassword)
	if err != nil {
		return errors.Wrapf(err, "Failed to initialize Gerrit REST client for %v/%v", instance.Namespace, instance.Name)
	}

	vLog.V(1).Info("rest client has been initialized.")

	return nil
}

func (s ComponentService) getGerritRestApiUrl(instance *gerritApi.Gerrit) (string, error) {
	if instance.Spec.RestAPIUrl != "" {
		return instance.Spec.RestAPIUrl, nil
	}

	gerritApiUrl := fmt.Sprintf("http://%v.%v:%v/%v", instance.Name, instance.Namespace, spec.GerritPort,
		instance.Spec.GetBasePath())

	if !s.runningInCluster() {
		h, sc, err := s.PlatformService.GetExternalEndpoint(instance.Namespace, instance.Name)
		if err != nil {
			return "", errors.Wrapf(err, "Failed to get external endpoint for %v/%v", instance.Namespace, instance.Name)
		}

		gerritApiUrl = fmt.Sprintf("%v://%v/%v", sc, h, instance.Spec.GetBasePath())
	}

	return gerritApiUrl, nil
}

func (s ComponentService) getGerritAdminPassword(instance *gerritApi.Gerrit) (string, error) {
	secretName := formatSecretName(instance.Name, spec.GerritAdminSecretPostfix)

	gerritAdminCredentials, err := s.PlatformService.GetSecretData(instance.Namespace, secretName)
	if err != nil {
		return "", errors.Wrapf(err, "Failed to get Secret %v for %v/%v", secretName, instance.Namespace, instance.Name)
	}

	return string(gerritAdminCredentials[password]), nil
}

func (s ComponentService) getGerritPodName(instance *gerritApi.Gerrit) (string, error) {
	selector := "app=" + instance.Name

	podList, err := s.PlatformService.GetPods(instance.Namespace, &metaV1.ListOptions{LabelSelector: selector})
	if err != nil {
		return "", err
	}

	// An evicted pod stays in the list after its replacement runs.
	pods := slices.DeleteFunc(podList.Items, func(pod coreV1Api.Pod) bool {
		return pod.Status.Phase == coreV1Api.PodFailed || pod.Status.Phase == coreV1Api.PodSucceeded
	})

	if len(pods) != 1 {
		return "", fmt.Errorf("found %d pods with the label %s, expected 1", len(pods), selector)
	}

	return pods[0].Name, nil
}

// bootstrapAdminPassword replaces the initial admin password with adminPassword.
// It creates the admin account first if Gerrit refuses the initial password.
func (s ComponentService) bootstrapAdminPassword(
	instance *gerritApi.Gerrit,
	gerritApiUrl, adminPassword, gerritScriptsPath, podName string,
) error {
	replacePassword := func() error {
		return s.gerritClient.ReplacePassword(gerritApiUrl, spec.GerritDefaultAdminUser,
			spec.GerritDefaultAdminPassword, adminPassword)
	}

	err := replacePassword()
	if !gerritClient.IsErrUnauthorized(err) {
		return err
	}

	err = s.gerritClient.InitAdminUser(instance, s.PlatformService, gerritScriptsPath, podName)
	if err != nil {
		return fmt.Errorf("failed to initialize Gerrit Admin User: %w", err)
	}

	err = replacePassword()
	if gerritClient.IsErrUnauthorized(err) {
		return fmt.Errorf("password in Secret %s does not match Gerrit: %w",
			formatSecretName(instance.Name, spec.GerritAdminSecretPostfix), err)
	}

	return err
}

// correctSiteOwner changes the owner of the site only when a file has a wrong owner:
// the change goes over all Gerrit data.
func (s ComponentService) correctSiteOwner(podNamespace, podName string) error {
	wrongOwner, err := s.execInPod(podNamespace, podName,
		`find /var/gerrit/review_site \( ! -user gerrit2 -o ! -group gerrit2 \) -print -quit`)
	if err != nil {
		return err
	}

	if wrongOwner == "" {
		return nil
	}

	log.Info("changing the owner of the Gerrit site", "first file with a wrong owner", wrongOwner)

	_, err = s.execInPod(podNamespace, podName, "chown -R gerrit2:gerrit2 /var/gerrit/review_site")

	return err
}

func (s ComponentService) execInPod(podNamespace, podName, command string) (string, error) {
	stdout, _, err := s.PlatformService.ExecInPod(podNamespace, podName, []string{"/bin/sh", "-c", command})
	if err != nil {
		return "", fmt.Errorf("failed to exec command %q in a pod %q: %w", command, podName, err)
	}

	output, err := io.ReadAll(stdout)
	if err != nil {
		return "", fmt.Errorf("failed to read the output of command %q in a pod %q: %w", command, podName, err)
	}

	return strings.TrimSpace(string(output)), nil
}

// setAnnotation add key:value to current resource annotation.
func (ComponentService) setAnnotation(instance *gerritApi.Gerrit, key, value string) {
	if len(instance.Annotations) == 0 {
		instance.Annotations = map[string]string{
			key: value,
		}
	} else {
		instance.Annotations[key] = value
	}
}

func formatSecretName(name, postfix string) string {
	return fmt.Sprintf("%s-%s", name, postfix)
}

// createGitServerSecret creates the Secret for access to Gerrit over HTTPS as the CI user.
func (s ComponentService) createGitServerSecret(instance *gerritApi.Gerrit, ciUserPassword []byte) error {
	// CreateSecret never updates a Secret: an empty token would stay.
	if len(ciUserPassword) == 0 {
		existing, err := s.PlatformService.GetSecretData(instance.Namespace, spec.GitServerSecretName)
		if err != nil {
			return fmt.Errorf("failed to get secret %s: %w", spec.GitServerSecretName, err)
		}

		if existing != nil {
			return nil
		}

		return fmt.Errorf("failed to create secret %s: password of user %s is empty",
			spec.GitServerSecretName, spec.GerritDefaultCiUserUser)
	}

	err := s.PlatformService.CreateSecret(
		instance,
		spec.GitServerSecretName,
		map[string][]byte{
			secretKeyUsername: []byte(spec.GerritDefaultCiUserUser),
			secretKeyToken:    ciUserPassword,
			// Gerrit webhooks have no signature. The key keeps the Secret format of the other Git providers.
			secretKeyWebhookToken: []byte(uniuri.New()),
		},
		map[string]string{
			secretTypeLabel: secretTypeRepository,
		},
	)
	if err != nil {
		return fmt.Errorf("failed to create secret %s: %w", spec.GitServerSecretName, err)
	}

	return nil
}

// exposeArgoCDConfiguration creates argocd user in Gerrit and adds this user to the ReadOnly group.
// It stores the login argocd and a generated password in a Secret.
func (s *ComponentService) exposeArgoCDConfiguration(_ context.Context, gerrit *gerritApi.Gerrit) error {
	argoUserSecretName := formatSecretName(gerrit.Name, spec.GerritArgoUserSecretPostfix)
	argoUserSecretData := map[string][]byte{
		user:     []byte(spec.GerritArgoUser),
		password: []byte(uniuri.New()),
	}

	err := s.PlatformService.CreateSecret(
		gerrit,
		argoUserSecretName,
		argoUserSecretData,
		map[string]string{},
	)
	if err != nil {
		return fmt.Errorf("failed to create secret %s: %w", argoUserSecretName, err)
	}

	argoUserAnnotationKey := helpers.GenerateAnnotationKey(spec.EdpArgoUserSuffix)
	s.setAnnotation(gerrit, argoUserAnnotationKey, argoUserSecretName)

	// CreateSecret never updates a Secret: the stored password can differ from the generated one.
	argoUserCredentials, err := s.PlatformService.GetSecretData(gerrit.Namespace, argoUserSecretName)
	if err != nil {
		return fmt.Errorf("failed to get secret %s: %w", argoUserSecretName, err)
	}

	err = s.gerritClient.CreateUser(
		spec.GerritArgoUser,
		string(argoUserCredentials[password]),
		"argo cd user",
	)
	if err != nil {
		return fmt.Errorf("unable to create ArgoCD user in Gerrit: %w", err)
	}

	err = s.gerritClient.AddUserToGroups(spec.GerritArgoUser, []string{spec.GerritReadOnlyGroupName})
	if err != nil {
		return fmt.Errorf("unable to add ArgoCD user to %s group in Gerrit: %w", spec.GerritReadOnlyGroupName, err)
	}

	return nil
}
