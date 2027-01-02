package gerrit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-logr/logr/funcr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sFake "k8s.io/client-go/kubernetes/fake"
	k8sTesting "k8s.io/client-go/testing"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gerritService "github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/k8s"
)

type testPlatform struct {
	k8s.K8SService
	isReady func() bool
}

func (p *testPlatform) IsDeploymentReady(*gerritApi.Gerrit) (bool, error) {
	return p.isReady(), nil
}

type adminSecretsEnv struct {
	rg        ReconcileGerrit
	client    client.Client
	clientset *k8sFake.Clientset
	platform  *testPlatform
}

func newAdminSecretsEnv(t *testing.T, status, restURL string, secrets ...*coreV1Api.Secret) *adminSecretsEnv {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	instance := createGerritByStatus(status)
	instance.Spec.RestAPIUrl = restURL

	env := &adminSecretsEnv{
		client:    fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(instance).WithObjects(instance).Build(),
		clientset: k8sFake.NewClientset(),
	}

	for _, secret := range secrets {
		_, err := env.clientset.CoreV1().Secrets(namespace).Create(context.Background(), secret, metaV1.CreateOptions{})
		require.NoError(t, err)
	}

	env.platform = &testPlatform{
		K8SService: k8s.K8SService{Scheme: scheme, CoreClient: env.clientset.CoreV1()},
		isReady:    func() bool { return true },
	}
	env.rg = ReconcileGerrit{
		client:  env.client,
		service: gerritService.NewComponentService(env.platform, env.client, scheme),
	}

	return env
}

func (e *adminSecretsEnv) reconcile(ctx context.Context) (reconcile.Result, error) {
	return e.rg.Reconcile(ctx, reconcile.Request{NamespacedName: nsn})
}

func (e *adminSecretsEnv) secretData(t *testing.T, secretName string) map[string][]byte {
	t.Helper()

	secret, err := e.clientset.CoreV1().Secrets(namespace).Get(context.Background(), secretName, metaV1.GetOptions{})
	require.NoError(t, err)

	return secret.Data
}

func (e *adminSecretsEnv) statusError(t *testing.T) string {
	t.Helper()

	instance := &gerritApi.Gerrit{}
	require.NoError(t, e.client.Get(context.Background(), nsn, instance))

	return instance.Status.Error
}

func adminPasswordSecret(key, value string) *coreV1Api.Secret {
	return &coreV1Api.Secret{
		ObjectMeta: metaV1.ObjectMeta{Name: name + "-admin-password", Namespace: namespace},
		Data:       map[string][]byte{key: []byte(value)},
	}
}

func TestReconcileGerrit_Reconcile_AdminSecretsBeforeReadiness(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"", StatusInstall, StatusCreated, StatusReady} {
		t.Run("status "+status, func(t *testing.T) {
			t.Parallel()

			env := newAdminSecretsEnv(t, status, "")
			env.platform.isReady = func() bool {
				assert.NotEmpty(t, env.secretData(t, name+"-admin-token")["hash"])

				return false
			}

			result, err := env.reconcile(context.Background())
			require.NoError(t, err)
			assert.Equal(t, RequeueTime10, result.RequeueAfter)
			assert.NotEmpty(t, env.secretData(t, name+"-admin-password")["password"])
			assert.NotEmpty(t, env.secretData(t, name+"-admin-token")["hash"])
		})
	}
}

func TestReconcileGerrit_Reconcile_AdminSecretsAreNotInTheLog(t *testing.T) {
	const adminPassword = "person-made-value"

	var (
		mu  sync.Mutex
		log strings.Builder
	)

	logger := funcr.New(func(prefix, args string) {
		mu.Lock()
		defer mu.Unlock()

		log.WriteString(prefix + args + "\n")
	}, funcr.Options{Verbosity: 10})
	ctrl.SetLogger(logger)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, sent, _ := r.BasicAuth()

		http.Error(w, "wrong password: "+sent, http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)

	tests := []struct {
		name    string
		key     string
		failed  string
		wantErr string
	}{
		{name: "login is refused", key: "password", wantErr: "the password in Secret name-admin-password does not match Gerrit"},
		{name: "hash is not stored", key: "password", failed: name + "-admin-token", wantErr: "failed to create Secret name-admin-token"},
		{name: "password has another key", key: "other", wantErr: "the key password of Secret name-admin-password is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAdminSecretsEnv(t, StatusReady, server.URL+"/a/", adminPasswordSecret(tt.key, adminPassword))
			hash := "no hash"

			env.clientset.PrependReactor("create", "secrets", func(action k8sTesting.Action) (bool, runtime.Object, error) {
				secret := action.(k8sTesting.CreateAction).GetObject().(*coreV1Api.Secret)
				hash = string(secret.Data["hash"])

				return secret.Name == tt.failed, nil, assert.AnError
			})

			_, err := env.reconcile(ctrl.LoggerInto(context.Background(), logger))
			require.ErrorContains(t, err, tt.wantErr)

			statusError := env.statusError(t)
			assert.Contains(t, statusError, tt.wantErr)

			mu.Lock()
			defer mu.Unlock()

			require.Contains(t, log.String(), "name-admin-password")

			for _, text := range []string{err.Error(), statusError, log.String()} {
				assert.NotContains(t, text, adminPassword)
				assert.NotContains(t, text, hash)
			}
		})
	}
}
