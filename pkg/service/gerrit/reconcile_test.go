package gerrit

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sFake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

// restGerrit is the REST API of a Gerrit that has its groups.
type restGerrit struct {
	*httptest.Server
	// adminPassword is the password that Gerrit accepts for admin.
	adminPassword string
	accounts      map[string]bool
	// created holds the request body of each account create.
	created map[string]string
}

func newRestGerrit(t *testing.T, adminPassword string, accounts ...string) *restGerrit {
	t.Helper()

	g := &restGerrit{adminPassword: adminPassword, accounts: map[string]bool{}, created: map[string]string{}}
	for _, account := range accounts {
		g.accounts[account] = true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /a/config/server/summary", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("PUT /a/accounts/self/tokens/default", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Token string `json:"token"`
		}{}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))

		g.adminPassword = body.Token

		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /a/accounts/{user}", func(w http.ResponseWriter, r *http.Request) {
		if !g.accounts[r.PathValue("user")] {
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("PUT /a/accounts/{user}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		g.created[r.PathValue("user")] = string(body)

		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /a/groups/{group}", func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte(")]}'\n{\"id\":\"uuid\"}"))
		assert.NoError(t, err)
	})
	mux.HandleFunc("PUT /a/groups/{group}/members/{user}", func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte(")]}'\n{\"_account_id\":1000096}"))
		assert.NoError(t, err)
	})

	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, userPassword, _ := r.BasicAuth(); user != "admin" || userPassword != g.adminPassword {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(g.Close)

	return g
}

type reconcileEnv struct {
	service   ComponentService
	instance  *gerritApi.Gerrit
	clientset *k8sFake.Clientset
}

// newReconcileEnv returns a service with real clients for Gerrit and the Secrets.
func newReconcileEnv(t *testing.T, server *restGerrit, secrets ...*coreV1Api.Secret) *reconcileEnv {
	t.Helper()

	instance := CreateGerritInstance()
	instance.Spec.RestAPIUrl = server.URL + "/a/"

	cl, instance := storeGerrit(t, instance)

	ps, clientset, _ := newSecretStore(t, secrets...)
	ps.On("GetPods", namespace, mock.Anything).Return(&coreV1Api.PodList{Items: make([]coreV1Api.Pod, 1)}, nil)
	ps.On("ExecInPod", namespace, mock.Anything, mock.Anything).Return(strings.NewReader(""), nil, nil)

	return &reconcileEnv{
		service: ComponentService{
			PlatformService: ps,
			gerritClient:    &gerritClient.Client{},
			client:          cl,
		},
		instance:  instance,
		clientset: clientset,
	}
}

func (e *reconcileEnv) reconcile(t *testing.T) {
	t.Helper()

	require.NoError(t, e.service.Configure(context.Background(), e.instance))

	_, err := e.service.ExposeConfiguration(context.Background(), e.instance)
	require.NoError(t, err)
}

func (e *reconcileEnv) secrets(t *testing.T) map[string]map[string][]byte {
	t.Helper()

	list, err := e.clientset.CoreV1().Secrets(namespace).List(context.Background(), metaV1.ListOptions{})
	require.NoError(t, err)

	secrets := map[string]map[string][]byte{}
	for i := range list.Items {
		secrets[list.Items[i].Name] = list.Items[i].Data
	}

	return secrets
}

func TestComponentService_Reconcile_NewGerrit(t *testing.T) {
	t.Parallel()

	// A new Gerrit accepts only the initial password.
	server := newRestGerrit(t, spec.GerritDefaultAdminPassword)
	env := newReconcileEnv(t, server)

	env.reconcile(t)

	secrets := env.secrets(t)
	assert.ElementsMatch(t,
		[]string{"name-admin-password", "name-ciuser-password", "name-argocd-password", "ci-gerrit"},
		slices.Collect(maps.Keys(secrets)))
	assert.Equal(t, map[string]string{
		"edp.epam.com/ci-credentials":     "name-ciuser-password",
		"edp.epam.com/argocd-credentials": "name-argocd-password",
	}, env.instance.Annotations)

	require.Len(t, server.created, 2)
	assert.JSONEq(t,
		`{"name":"EDP CI bot","tokens":[{"id":"default","token":"`+
			string(secrets["name-ciuser-password"][password])+`"}]}`,
		server.created["edp-ci"])
	assert.JSONEq(t,
		`{"name":"argo cd user","tokens":[{"id":"default","token":"`+
			string(secrets["name-argocd-password"][password])+`"}]}`,
		server.created["argocd"])
}

func TestComponentService_Reconcile_ReadyGerrit(t *testing.T) {
	t.Parallel()

	ready := []*coreV1Api.Secret{
		newSecret("name-admin-password", map[string][]byte{password: []byte(testStoredPassword)}),
		ciUserSecret(storedCiUserPassword),
		newSecret("name-argocd-password", map[string][]byte{password: []byte("stored-argocd")}),
		newSecret("ci-gerrit", map[string][]byte{"token": []byte(storedCiUserPassword)}),
	}

	server := newRestGerrit(t, testStoredPassword, "edp-ci", "argocd")
	env := newReconcileEnv(t, server, ready...)

	env.reconcile(t)

	secrets := env.secrets(t)
	require.Len(t, secrets, len(ready))

	for _, secret := range ready {
		assert.Equal(t, secret.Data, secrets[secret.Name], secret.Name)
	}

	assert.Empty(t, server.created)
	assert.Equal(t, testStoredPassword, server.adminPassword)
}

// A reconcile can start with an instance that is older than the stored one.
func TestComponentService_ExposeConfiguration_OutdatedInstance(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := newReconcileEnv(t, newRestGerrit(t, testStoredPassword),
		newSecret("name-admin-password", map[string][]byte{password: []byte(testStoredPassword)}))
	key := client.ObjectKeyFromObject(env.instance)

	require.NoError(t, env.service.client.Get(ctx, key, env.instance))

	newer := env.instance.DeepCopy()
	newer.Labels = map[string]string{"changed": "true"}
	require.NoError(t, env.service.client.Update(ctx, newer))

	_, err := env.service.ExposeConfiguration(ctx, env.instance)
	require.NoError(t, err)

	stored := &gerritApi.Gerrit{}
	require.NoError(t, env.service.client.Get(ctx, key, stored))
	assert.Equal(t, newer.Labels, stored.Labels)
	assert.Equal(t, map[string]string{
		"edp.epam.com/ci-credentials":     "name-ciuser-password",
		"edp.epam.com/argocd-credentials": "name-argocd-password",
	}, stored.Annotations)
}
