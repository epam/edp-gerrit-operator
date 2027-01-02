package gerrit

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"

	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const (
	testRestURL        = ":///a/"
	testStoredPassword = "stored-value"
)

// newBootstrapEnv returns a service whose stored admin password gets storedStatus from Gerrit.
func newBootstrapEnv(t *testing.T, storedStatus int) (ComponentService, *gerritClientMocks.ClientInterface) {
	t.Helper()

	ps := &pmock.PlatformService{}
	ps.On("GetExternalEndpoint", mock.Anything, mock.Anything).Return("", "", nil)
	ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", mock.Anything, mock.Anything).
		Return(map[string][]byte{password: []byte(testStoredPassword)}, nil)
	ps.On("GetPods", mock.Anything, mock.Anything).Return(&coreV1Api.PodList{Items: make([]coreV1Api.Pod, 1)}, nil)

	gc := &gerritClientMocks.ClientInterface{}
	gc.On("InitNewRestClient", mock.Anything, testRestURL, "admin", testStoredPassword).Return(nil)
	gc.On("CheckCredentials").Return(storedStatus, nil)
	gc.On("GroupExists", mock.Anything).Return(true, nil)

	return ComponentService{PlatformService: ps, gerritClient: gc}, gc
}

func onReplacePassword(gc *gerritClientMocks.ClientInterface, err error) {
	gc.On("ReplacePassword", testRestURL, "admin", "secret", testStoredPassword).Return(err).Once()
}

func TestComponentService_Configure_AdminPasswordOfNewGerrit(t *testing.T) {
	svc, gc := newBootstrapEnv(t, http.StatusUnauthorized)
	onReplacePassword(gc, nil)

	require.NoError(t, svc.Configure(context.Background(), configuredGerrit()))

	gc.AssertNumberOfCalls(t, "ReplacePassword", 1)
}

func TestComponentService_Configure_NoBootstrapWithValidAdminPassword(t *testing.T) {
	svc, gc := newBootstrapEnv(t, http.StatusOK)

	require.NoError(t, svc.Configure(context.Background(), configuredGerrit()))

	gc.AssertNotCalled(t, "ReplacePassword", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestComponentService_Configure_AdminPasswordError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantAdvice bool
	}{
		{name: "request fails", err: assert.AnError},
		{name: "initial password is refused", err: gerrit.UnauthorizedError("refused"), wantAdvice: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, gc := newBootstrapEnv(t, http.StatusUnauthorized)
			onReplacePassword(gc, tt.err)

			err := svc.Configure(context.Background(), configuredGerrit())
			require.ErrorIs(t, err, tt.err)

			assert.NotContains(t, err.Error(), testStoredPassword)
			assert.Equal(t, tt.wantAdvice, strings.Contains(err.Error(),
				"the admin account is missing or the password in Secret name-admin-password does not match Gerrit: "+
					"only the chart makes the account, at the start of its Gerrit pod"))
			gc.AssertNumberOfCalls(t, "ReplacePassword", 1)
		})
	}
}
