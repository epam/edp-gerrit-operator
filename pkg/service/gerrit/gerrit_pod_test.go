package gerrit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
)

// An evicted pod stays in the cluster next to the pod that replaces it.
func TestComponentService_getGerritPodName_EndedPods(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	ps.On("GetPods", mock.Anything, mock.Anything).Return(&coreV1Api.PodList{Items: []coreV1Api.Pod{
		newPod("evicted", coreV1Api.PodFailed),
		newPod("running", coreV1Api.PodRunning),
		newPod("completed", coreV1Api.PodSucceeded),
	}}, nil)

	podName, err := ComponentService{PlatformService: ps}.getGerritPodName(CreateGerritInstance())
	require.NoError(t, err)
	assert.Equal(t, "running", podName)
}

func newPod(podName string, phase coreV1Api.PodPhase) coreV1Api.Pod {
	return coreV1Api.Pod{
		ObjectMeta: metaV1.ObjectMeta{Name: podName},
		Status:     coreV1Api.PodStatus{Phase: phase},
	}
}
