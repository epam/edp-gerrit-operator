package gerrit

import (
	"context"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sFake "k8s.io/client-go/kubernetes/fake"
	k8sTesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/k8s"
)

const storedCiUserPassword = "stored-password"

type exposeEnv struct {
	service      ComponentService
	instance     *gerritApi.Gerrit
	clientset    *k8sFake.Clientset
	gerritClient *gerritClientMocks.ClientInterface
}

// newSecretStore returns a platform service that keeps its Secrets in a fake cluster with the given ones.
func newSecretStore(
	t *testing.T,
	secrets ...*coreV1Api.Secret,
) (*pmock.PlatformService, *k8sFake.Clientset, *runtime.Scheme) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	clientset := k8sFake.NewClientset()

	for _, secret := range secrets {
		_, err := clientset.CoreV1().Secrets(namespace).Create(context.Background(), secret, metaV1.CreateOptions{})
		require.NoError(t, err)
	}

	store := &k8s.K8SService{Scheme: scheme, CoreClient: clientset.CoreV1()}

	ps := &pmock.PlatformService{}
	ps.On("GetSecretData", mock.Anything, mock.Anything).Return(store.GetSecretData)
	ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(store.CreateSecret)

	return ps, clientset, scheme
}

func newExposeEnv(t *testing.T, secrets ...*coreV1Api.Secret) *exposeEnv {
	t.Helper()

	instance := CreateGerritInstance()

	ps, clientset, scheme := newSecretStore(t, secrets...)
	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return(h, sc, nil)

	gerritClient := &gerritClientMocks.ClientInterface{}
	gerritClient.On("InitNewRestClient", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	gerritClient.On("CreateUser", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	return &exposeEnv{
		service: ComponentService{
			PlatformService: ps,
			gerritClient:    gerritClient,
			client:          fake.NewClientBuilder().WithScheme(scheme).WithObjects(instance).Build(),
		},
		instance:     instance,
		clientset:    clientset,
		gerritClient: gerritClient,
	}
}

func (e *exposeEnv) expose() error {
	_, err := e.service.ExposeConfiguration(context.Background(), e.instance)

	return err
}

func (e *exposeEnv) secret(name string) (*coreV1Api.Secret, error) {
	return e.clientset.CoreV1().Secrets(e.instance.Namespace).Get(context.Background(), name, metaV1.GetOptions{})
}

func newSecret(secretName string, data map[string][]byte) *coreV1Api.Secret {
	return &coreV1Api.Secret{ObjectMeta: metaV1.ObjectMeta{Name: secretName, Namespace: namespace}, Data: data}
}

func ciUserSecret(userPassword string) *coreV1Api.Secret {
	return newSecret(formatSecretName(name, spec.GerritDefaultCiUserSecretPostfix),
		map[string][]byte{password: []byte(userPassword)})
}

func TestComponentService_ExposeConfiguration_CreatesGitServerSecret(t *testing.T) {
	t.Parallel()

	env := newExposeEnv(t, ciUserSecret(storedCiUserPassword))
	env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

	require.NoError(t, env.expose())

	got, err := env.secret("ci-gerrit")
	require.NoError(t, err)
	assert.Len(t, got.Data, 3)
	assert.Equal(t, "edp-ci", string(got.Data["username"]))
	assert.Equal(t, storedCiUserPassword, string(got.Data["token"]))
	assert.NotEmpty(t, got.Data["secretString"])
	assert.Equal(t, "repository", got.Labels["app.edp.epam.com/secret-type"])
}

func TestComponentService_ExposeConfiguration_KeepsExistingGitServerSecret(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"stored CI user password":       storedCiUserPassword,
		"empty stored CI user password": "",
	}

	for testName, userPassword := range tests {
		t.Run(testName, func(t *testing.T) {
			t.Parallel()

			own := map[string][]byte{"username": []byte("own-user"), "token": []byte("own-token")}

			env := newExposeEnv(t, ciUserSecret(userPassword), &coreV1Api.Secret{
				ObjectMeta: metaV1.ObjectMeta{Name: "ci-gerrit", Namespace: namespace},
				Data:       own,
			})
			env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

			require.NoError(t, env.expose())

			got, err := env.secret("ci-gerrit")
			require.NoError(t, err)
			assert.Equal(t, own, got.Data)
			assert.Empty(t, got.Labels)
		})
	}
}

func TestComponentService_ExposeConfiguration_EmptyCiUserPassword(t *testing.T) {
	t.Parallel()

	env := newExposeEnv(t, ciUserSecret(""))
	env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

	require.ErrorContains(t, env.expose(), "password of user edp-ci is empty")

	_, err := env.secret("ci-gerrit")
	assert.True(t, k8sErrors.IsNotFound(err), "ci-gerrit must not exist, got error: %v", err)
}

func TestComponentService_ExposeConfiguration_GitServerSecretCreateError(t *testing.T) {
	t.Parallel()

	env := newExposeEnv(t, ciUserSecret(storedCiUserPassword))
	env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)
	env.clientset.PrependReactor("create", "secrets", func(action k8sTesting.Action) (bool, runtime.Object, error) {
		secret := action.(k8sTesting.CreateAction).GetObject().(*coreV1Api.Secret)

		return secret.Name == "ci-gerrit", nil, errors.New("test")
	})

	require.ErrorContains(t, env.expose(), "failed to create secret ci-gerrit")
}

func TestComponentService_ExposeConfiguration_GitServerSecretOnRetry(t *testing.T) {
	t.Parallel()

	t.Run("run fails before the secret is created", func(t *testing.T) {
		t.Parallel()

		env := newExposeEnv(t)
		env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(errors.New("test")).Once()
		env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

		require.Error(t, env.expose())

		_, err := env.secret("ci-gerrit")
		require.True(t, k8sErrors.IsNotFound(err), "ci-gerrit must not exist, got error: %v", err)

		stored, err := env.secret(formatSecretName(name, spec.GerritDefaultCiUserSecretPostfix))
		require.NoError(t, err)
		require.NotEmpty(t, stored.Data[password])

		require.NoError(t, env.expose())

		got, err := env.secret("ci-gerrit")
		require.NoError(t, err)
		assert.Equal(t, stored.Data[password], got.Data["token"])
	})

	t.Run("run fails after the secret is created", func(t *testing.T) {
		t.Parallel()

		env := newExposeEnv(t, ciUserSecret(storedCiUserPassword))
		env.gerritClient.On("AddUserToGroups", mock.Anything, []string{spec.GerritReadOnlyGroupName}).
			Return(errors.New("test")).Once()
		env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

		require.Error(t, env.expose())

		created, err := env.secret("ci-gerrit")
		require.NoError(t, err)

		require.NoError(t, env.expose())

		got, err := env.secret("ci-gerrit")
		require.NoError(t, err)
		assert.Equal(t, created.Data, got.Data)
	})
}
