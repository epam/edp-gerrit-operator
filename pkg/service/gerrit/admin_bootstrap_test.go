package gerrit

import (
	"context"
	"errors"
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
	ps.On("ExecInPod", mock.Anything, mock.Anything, mock.Anything).Return(strings.NewReader(""), nil, nil)

	gc := &gerritClientMocks.ClientInterface{}
	gc.On("InitNewRestClient", mock.Anything, testRestURL, "admin", testStoredPassword).Return(nil)
	gc.On("CheckCredentials").Return(storedStatus, nil)
	gc.On("GroupExists", mock.Anything).Return(true, nil)

	return ComponentService{PlatformService: ps, gerritClient: gc}, gc
}

func onReplacePassword(gc *gerritClientMocks.ClientInterface, err error) {
	gc.On("ReplacePassword", testRestURL, "admin", "secret", testStoredPassword).Return(err).Once()
}

func onInitAdminUser(gc *gerritClientMocks.ClientInterface, err error) {
	gc.On("InitAdminUser", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(err).Once()
}

func TestComponentService_Configure_AdminPasswordOfNewGerrit(t *testing.T) {
	svc, gc := newBootstrapEnv(t, http.StatusUnauthorized)
	onReplacePassword(gc, gerrit.UnauthorizedError("refused"))
	onInitAdminUser(gc, nil)
	onReplacePassword(gc, nil)

	require.NoError(t, svc.Configure(context.Background(), configuredGerrit()))

	gc.AssertNumberOfCalls(t, "InitAdminUser", 1)
	gc.AssertNumberOfCalls(t, "ReplacePassword", 2)
}

func TestComponentService_Configure_AdminPasswordAfterInterruptedBootstrap(t *testing.T) {
	svc, gc := newBootstrapEnv(t, http.StatusUnauthorized)
	onReplacePassword(gc, nil)

	require.NoError(t, svc.Configure(context.Background(), configuredGerrit()))

	gc.AssertNotCalled(t, "InitAdminUser", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestComponentService_Configure_NoBootstrapWithValidAdminPassword(t *testing.T) {
	svc, gc := newBootstrapEnv(t, http.StatusOK)

	require.NoError(t, svc.Configure(context.Background(), configuredGerrit()))

	gc.AssertNotCalled(t, "InitAdminUser", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	gc.AssertNotCalled(t, "ReplacePassword", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestComponentService_Configure_AdminPasswordError(t *testing.T) {
	errTest := errors.New("test")

	tests := []struct {
		name          string
		setUp         func(gc *gerritClientMocks.ClientInterface)
		wantErr       error
		wantPasswords int
		wantInits     int
		wantMismatch  bool
	}{
		{
			name:          "first login fails",
			setUp:         func(gc *gerritClientMocks.ClientInterface) { onReplacePassword(gc, errTest) },
			wantErr:       errTest,
			wantPasswords: 1,
		},
		{
			name: "init script fails",
			setUp: func(gc *gerritClientMocks.ClientInterface) {
				onReplacePassword(gc, gerrit.UnauthorizedError("refused"))
				onInitAdminUser(gc, errTest)
			},
			wantErr:       errTest,
			wantPasswords: 1,
			wantInits:     1,
		},
		{
			name: "initial password is refused after the init script",
			setUp: func(gc *gerritClientMocks.ClientInterface) {
				onReplacePassword(gc, gerrit.UnauthorizedError("first login"))
				onInitAdminUser(gc, nil)
				onReplacePassword(gc, gerrit.UnauthorizedError("second login"))
			},
			wantErr:       gerrit.UnauthorizedError("second login"),
			wantPasswords: 2,
			wantInits:     1,
			wantMismatch:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, gc := newBootstrapEnv(t, http.StatusUnauthorized)
			tt.setUp(gc)

			err := svc.Configure(context.Background(), configuredGerrit())
			require.ErrorIs(t, err, tt.wantErr)

			assert.NotContains(t, err.Error(), testStoredPassword)
			assert.Equal(t, tt.wantMismatch,
				strings.Contains(err.Error(), "Secret name-admin-password does not match Gerrit"))
			gc.AssertNumberOfCalls(t, "ReplacePassword", tt.wantPasswords)
			gc.AssertNumberOfCalls(t, "InitAdminUser", tt.wantInits)
		})
	}
}
