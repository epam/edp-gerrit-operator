package gerritproject

import (
	"context"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const testProject = "team/app"

func gerritWithUID(name string) *gerritApi.Gerrit {
	return &gerritApi.Gerrit{ObjectMeta: metaV1.ObjectMeta{Namespace: "ns", Name: name, UID: types.UID(name)}}
}

func syncedProject(gr *gerritApi.Gerrit, objectName, projectName string) *gerritApi.GerritProject {
	return &gerritApi.GerritProject{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace:       gr.Namespace,
			Name:            objectName,
			Labels:          map[string]string{createdByLabel: createdByLabelSync},
			Finalizers:      []string{finalizerName},
			OwnerReferences: []metaV1.OwnerReference{{Kind: "Gerrit", Name: gr.Name, UID: gr.UID}},
		},
		Spec: gerritApi.GerritProjectSpec{Name: projectName, OwnerName: gr.Name},
	}
}

func isGerrit(name string) any {
	return mock.MatchedBy(func(gr *gerritApi.Gerrit) bool { return gr.Name == name })
}

func exists(t *testing.T, cl client.Client, obj client.Object) bool {
	t.Helper()

	err := cl.Get(context.Background(), client.ObjectKeyFromObject(obj), &gerritApi.GerritProject{})
	if k8sErrors.IsNotFound(err) {
		return false
	}

	require.NoError(t, err)

	return true
}

func TestSyncBackendProjectsTick_ProjectIsNotInList(t *testing.T) {
	gr := gerritWithUID("ger1")

	tests := []struct {
		name        string
		change      func(prj *gerritApi.GerritProject)
		expect      func(clientMock *gerritClientMocks.ClientInterface)
		wantRemoved bool
		wantErr     string
	}{
		{
			name: "project is gone",
			expect: func(clientMock *gerritClientMocks.ClientInterface) {
				clientMock.On("GetProject", testProject).Return(nil, gerritClient.DoesNotExistError("not found")).Once()
			},
			wantRemoved: true,
		},
		{
			name: "project exists at the direct read",
			expect: func(clientMock *gerritClientMocks.ClientInterface) {
				clientMock.On("GetProject", testProject).Return(&gerritClient.Project{Name: testProject}, nil).Once()
			},
		},
		{
			name: "direct read fails",
			expect: func(clientMock *gerritClientMocks.ClientInterface) {
				clientMock.On("GetProject", testProject).Return(nil, errors.New("status: 503")).Once()
			},
			wantErr: "status: 503",
		},
		{
			name:   "object has no mark",
			change: func(prj *gerritApi.GerritProject) { prj.Labels = nil },
		},
		{
			name:   "object has no owner",
			change: func(prj *gerritApi.GerritProject) { prj.OwnerReferences = nil },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prj := syncedProject(gr, "ger1-team-app", testProject)
			if tt.change != nil {
				tt.change(prj)
			}

			clientMock := gerritClientMocks.NewClientInterface(t)
			clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{}, nil)

			if tt.expect != nil {
				tt.expect(clientMock)
			}

			rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, prj)

			err := rcn.syncBackendProjectsTick(context.Background())

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantRemoved, !exists(t, cl, prj))
		})
	}
}

func TestSyncBackendProjectsTick_ListFailureRemovesNothing(t *testing.T) {
	gr := gerritWithUID("ger1")
	prj := syncedProject(gr, "ger1-team-app", testProject)

	clientMock := gerritClientMocks.NewClientInterface(t)
	clientMock.On("ListProjects", "CODE").Return(nil, errors.New("timeout"))

	rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, prj)

	require.ErrorContains(t, rcn.syncBackendProjectsTick(context.Background()), "timeout")
	assert.True(t, exists(t, cl, prj))
}

func TestSyncBackendProjectsTick_TwoGerritsWithTheSameProject(t *testing.T) {
	first, second := gerritWithUID("ger1"), gerritWithUID("ger2")
	firstProject := syncedProject(first, "ger1-team-app", testProject)
	secondProject := syncedProject(second, "ger2-team-app", testProject)

	firstClient := gerritClientMocks.NewClientInterface(t)
	firstClient.On("ListProjects", "CODE").Return([]gerritClient.Project{}, nil)
	firstClient.On("GetProject", testProject).Return(nil, gerritClient.DoesNotExistError("not found")).Once()

	secondClient := gerritClientMocks.NewClientInterface(t)
	secondClient.On("ListProjects", "CODE").Return([]gerritClient.Project{{Name: testProject}}, nil)
	secondClient.On("ListProjectBranches", testProject).Return(nil, nil)

	serviceMock := gmock.NewInterface(t)
	serviceMock.On("GetRestClient", isGerrit(first.Name)).Return(firstClient, nil)
	serviceMock.On("GetRestClient", isGerrit(second.Name)).Return(secondClient, nil)

	rcn, cl, _ := newTestReconcile(t, nil, interceptor.Funcs{}, first, second, firstProject, secondProject)
	rcn.service = serviceMock

	require.NoError(t, rcn.syncBackendProjectsTick(context.Background()))
	assert.False(t, exists(t, cl, firstProject))
	assert.True(t, exists(t, cl, secondProject))
}

func TestSyncBackendProjectsTick_FailureDoesNotStopOtherProjects(t *testing.T) {
	gr := gerritWithUID("ger1")
	failed := syncedProject(gr, "ger1-failed", "failed")
	gone := syncedProject(gr, "ger1-gone", "gone")
	added := &gerritApi.GerritProject{ObjectMeta: metaV1.ObjectMeta{Namespace: "ns", Name: "ger1-added"}}

	clientMock := gerritClientMocks.NewClientInterface(t)
	clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{{Name: "added"}}, nil)
	clientMock.On("GetProject", "failed").Return(nil, errors.New("status: 500")).Once()
	clientMock.On("GetProject", "gone").Return(nil, gerritClient.DoesNotExistError("not found")).Once()
	clientMock.On("ListProjectBranches", "added").Return(nil, nil)

	rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, failed, gone)

	require.ErrorContains(t, rcn.syncBackendProjectsTick(context.Background()), "status: 500")
	assert.True(t, exists(t, cl, failed))
	assert.False(t, exists(t, cl, gone))
	assert.True(t, exists(t, cl, added))
}

func TestSyncBackendProjectsTick_NameOfGoneProjectIsUsedAgain(t *testing.T) {
	gr := gerritWithUID("ger1")
	gone := syncedProject(gr, "ger1-team-app", testProject)

	clientMock := gerritClientMocks.NewClientInterface(t)
	clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{{Name: "team-app"}}, nil)
	clientMock.On("GetProject", testProject).Return(nil, gerritClient.DoesNotExistError("not found")).Once()
	clientMock.On("ListProjectBranches", "team-app").Return(nil, nil)

	rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, gone)

	require.NoError(t, rcn.syncBackendProjectsTick(context.Background()))

	var got gerritApi.GerritProject
	require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(gone), &got))
	assert.Equal(t, "team-app", got.Spec.Name)
}

func TestSyncBackendProjectsTick_ChangedObjectStays(t *testing.T) {
	gr := gerritWithUID("ger1")

	tests := map[string][]string{
		"with the finalizer":    {finalizerName},
		"without the finalizer": nil,
	}

	for name, finalizers := range tests {
		t.Run(name, func(t *testing.T) {
			prj := syncedProject(gr, "ger1-team-app", testProject)
			prj.Finalizers = finalizers

			clientMock := gerritClientMocks.NewClientInterface(t)
			rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, prj)

			clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{}, nil)
			clientMock.On("GetProject", testProject).Run(func(mock.Arguments) {
				var current gerritApi.GerritProject
				require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(prj), &current))

				current.Labels = nil
				require.NoError(t, cl.Update(context.Background(), &current))
			}).Return(nil, gerritClient.DoesNotExistError("not found")).Once()

			require.Error(t, rcn.syncBackendProjectsTick(context.Background()))
			assert.True(t, exists(t, cl, prj))
		})
	}
}

func TestSyncBackendProjectsTick_FailureDoesNotStopOtherGerrits(t *testing.T) {
	first, second := gerritWithUID("ger1"), gerritWithUID("ger2")
	secondProject := syncedProject(second, "ger2-team-app", testProject)

	secondClient := gerritClientMocks.NewClientInterface(t)
	secondClient.On("ListProjects", "CODE").Return([]gerritClient.Project{}, nil)
	secondClient.On("GetProject", testProject).Return(nil, gerritClient.DoesNotExistError("not found")).Once()

	serviceMock := gmock.NewInterface(t)
	serviceMock.On("GetRestClient", isGerrit(first.Name)).Return(nil, errors.New("gerrit client fatal"))
	serviceMock.On("GetRestClient", isGerrit(second.Name)).Return(secondClient, nil)

	rcn, cl, _ := newTestReconcile(t, nil, interceptor.Funcs{}, first, second, secondProject)
	rcn.service = serviceMock

	require.ErrorContains(t, rcn.syncBackendProjectsTick(context.Background()), "ger1: unable to init gerrit client: gerrit client fatal")
	assert.False(t, exists(t, cl, secondProject))
}

func TestReconcile_Reconcile_ProjectOfSyncIsGone(t *testing.T) {
	gr := gerritWithUID("ger1")
	prj := syncedProject(gr, "ger1-team-app", testProject)

	clientMock := gerritClientMocks.NewClientInterface(t)
	clientMock.On("GetProject", testProject).Return(nil, gerritClient.DoesNotExistError("not found")).Once()

	rcn, cl, _ := newTestReconcile(t, clientMock, interceptor.Funcs{}, gr, prj)

	result, err := rcn.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(prj)})
	require.NoError(t, err)
	assert.Equal(t, requeueTime, result.RequeueAfter)

	var got gerritApi.GerritProject
	require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(prj), &got))
	assert.Contains(t, got.Status.Value, "project team/app does not exist in Gerrit")
	assert.Contains(t, got.Status.Value, createdByLabel)
}
