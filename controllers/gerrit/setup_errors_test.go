package gerrit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritService "github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
)

// A Secret other than the two of admin comes only from the step that exposes the configuration.
func TestReconcileGerrit_Reconcile_SetupDidNotRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		loginStatus int
		wantErr     string
	}{
		{name: "server error at the login check", loginStatus: http.StatusServiceUnavailable, wantErr: "status 503"},
		{name: "first error status", loginStatus: http.StatusBadRequest, wantErr: "status 400"},
		{name: "last error status", loginStatus: http.StatusHTTPVersionNotSupported, wantErr: "status 505"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.loginStatus)
			}))
			t.Cleanup(server.Close)

			instance := createGerritByStatus(StatusReady)
			instance.Spec.RestAPIUrl = server.URL + "/a/"

			cl := createClient(instance)

			ps := &pmock.PlatformService{}
			ps.On("IsDeploymentReady", mock.Anything).Return(true, nil)
			ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			ps.On("GetSecretData", mock.Anything, mock.Anything).
				Return(map[string][]byte{"password": []byte("stored-value")}, nil)

			rg := ReconcileGerrit{client: cl, service: gerritService.NewComponentService(ps, cl, cl.Scheme())}

			_, err := rg.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(instance)})
			require.ErrorContains(t, err, tt.wantErr)

			assert.NotContains(t, err.Error(), "stored-value")

			stored := &gerritApi.Gerrit{}
			require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(instance), stored))
			assert.Equal(t, StatusReady, stored.Status.Status)
			assert.Contains(t, stored.Status.Error, tt.wantErr)
			assert.NotContains(t, stored.Status.Error, "stored-value")

			ps.AssertNumberOfCalls(t, "CreateSecret", 2)
			ps.AssertCalled(t, "CreateSecret", mock.Anything, instance.Name+"-admin-password", mock.Anything, mock.Anything)
			ps.AssertCalled(t, "CreateSecret", mock.Anything, instance.Name+"-admin-token", mock.Anything, mock.Anything)
		})
	}
}
