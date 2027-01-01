package gerrit

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const (
	findWrongOwner = `find /var/gerrit/review_site \( ! -user gerrit2 -o ! -group gerrit2 \) -print -quit`
	changeOwner    = "chown -R gerrit2:gerrit2 /var/gerrit/review_site"
)

func onPodCommand(ps *pmock.PlatformService, command string) *mock.Call {
	return ps.On("ExecInPod", namespace, mock.Anything, []string{"/bin/sh", "-c", command})
}

// expectConfigure adds the answers of a Configure run with no error, except for the pod commands.
// An earlier expectation of the same call wins.
func expectConfigure(ps *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
	ps.On("GetExternalEndpoint", mock.Anything, mock.Anything).Return("", "", nil)
	ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", mock.Anything, mock.Anything).
		Return(map[string][]byte{password: []byte(testStoredPassword)}, nil)
	ps.On("GetPods", mock.Anything, mock.Anything).Return(&coreV1Api.PodList{Items: make([]coreV1Api.Pod, 1)}, nil)
	gc.On("InitNewRestClient", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	gc.On("CheckCredentials").Return(http.StatusOK, nil)
	gc.On("GroupExists", mock.Anything).Return(true, nil)
}

func TestComponentService_Configure_SiteOwner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		setUp        func(ps *pmock.PlatformService)
		wantCommands int
		wantErr      string
	}{
		{
			name: "correct owner",
			setUp: func(ps *pmock.PlatformService) {
				onPodCommand(ps, findWrongOwner).Return(strings.NewReader(""), nil, nil)
			},
			wantCommands: 1,
		},
		{
			name: "wrong owner",
			setUp: func(ps *pmock.PlatformService) {
				onPodCommand(ps, findWrongOwner).
					Return(strings.NewReader("/var/gerrit/review_site/etc/gerrit.config\n"), nil, nil)
				onPodCommand(ps, changeOwner).Return(strings.NewReader(""), nil, nil)
			},
			wantCommands: 2,
		},
		{
			name: "check fails",
			setUp: func(ps *pmock.PlatformService) {
				onPodCommand(ps, findWrongOwner).Return(nil, nil, assert.AnError)
			},
			wantCommands: 1,
			wantErr:      "find /var/gerrit/review_site",
		},
		{
			name: "output of the check is not readable",
			setUp: func(ps *pmock.PlatformService) {
				onPodCommand(ps, findWrongOwner).Return(iotest.ErrReader(assert.AnError), nil, nil)
			},
			wantCommands: 1,
			wantErr:      "find /var/gerrit/review_site",
		},
		{
			name: "change fails",
			setUp: func(ps *pmock.PlatformService) {
				onPodCommand(ps, findWrongOwner).Return(strings.NewReader("/var/gerrit/review_site\n"), nil, nil)
				onPodCommand(ps, changeOwner).Return(nil, nil, assert.AnError)
			},
			wantCommands: 2,
			wantErr:      changeOwner,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ps := &pmock.PlatformService{}
			tt.setUp(ps)

			gc := &gerritClientMocks.ClientInterface{}
			expectConfigure(ps, gc)

			err := ComponentService{PlatformService: ps, gerritClient: gc}.Configure(context.Background(), configuredGerrit())

			ps.AssertNumberOfCalls(t, "ExecInPod", tt.wantCommands)

			if tt.wantErr == "" {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, assert.AnError)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// An evicted pod stays in the cluster next to the pod that replaces it.
func TestComponentService_Configure_EndedPods(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	ps.On("GetPods", mock.Anything, mock.Anything).Return(&coreV1Api.PodList{Items: []coreV1Api.Pod{
		newPod("evicted", coreV1Api.PodFailed),
		newPod("running", coreV1Api.PodRunning),
		newPod("completed", coreV1Api.PodSucceeded),
	}}, nil)
	ps.On("ExecInPod", namespace, "running", mock.Anything).Return(strings.NewReader(""), nil, nil)

	gc := &gerritClientMocks.ClientInterface{}
	expectConfigure(ps, gc)

	require.NoError(t, ComponentService{PlatformService: ps, gerritClient: gc}.Configure(context.Background(), configuredGerrit()))

	ps.AssertNumberOfCalls(t, "ExecInPod", 1)
}

func newPod(podName string, phase coreV1Api.PodPhase) coreV1Api.Pod {
	return coreV1Api.Pod{
		ObjectMeta: metaV1.ObjectMeta{Name: podName},
		Status:     coreV1Api.PodStatus{Phase: phase},
	}
}
