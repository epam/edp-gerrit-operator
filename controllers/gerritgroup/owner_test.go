package gerritgroup

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

func reconcileGroup(
	t *testing.T, service *gmock.Interface, gerritInstance *gerritApi.Gerrit, instance *gerritApi.GerritGroup,
) (reconcile.Result, *gerritApi.GerritGroup) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(instance).WithObjects(gerritInstance, instance).Build()
	rcn := Reconcile{client: cl, service: service, log: commonmock.NewLogr()}

	result, err := rcn.Reconcile(context.Background(), reconcile.Request{NamespacedName: nsn})
	require.NoError(t, err)

	got := &gerritApi.GerritGroup{}
	require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(instance), got))

	return result, got
}

func TestReconcile_GerritInDeletion(t *testing.T) {
	tests := []struct {
		name   string
		owner  []metav1.OwnerReference
		status gerritApi.GerritGroupStatus
	}{
		{name: "new group"},
		{
			name:   "group that exists in Gerrit",
			owner:  []metav1.OwnerReference{{Kind: "Gerrit", Name: name}},
			status: gerritApi.GerritGroupStatus{ID: "id", GroupID: "1", Value: helper.StatusOK},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gerritInstance := createGerrit()
			gerritInstance.Finalizers = []string{metav1.FinalizerDeleteDependents}
			gerritInstance.DeletionTimestamp = &metav1.Time{Time: time.Now()}

			instance := createGerritGroupByOwner(tt.owner)
			instance.Status = tt.status

			// The mock fails the test at each call: no REST client is made.
			result, got := reconcileGroup(t, gmock.NewInterface(t), gerritInstance, instance)

			assert.Equal(t, `Gerrit resource "name" is in deletion, nothing is written to Gerrit`, got.Status.Value)
			assert.Equal(t, tt.status.ID, got.Status.ID)
			assert.Equal(t, tt.status.GroupID, got.Status.GroupID)
			assert.Equal(t, reconcile.Result{RequeueAfter: 10 * time.Second}, result)
			assert.Empty(t, got.Finalizers)
		})
	}
}

func TestReconcile_GerritNotInDeletion(t *testing.T) {
	tests := []struct {
		name       string
		status     gerritApi.GerritGroupStatus
		createErr  error
		wantStatus gerritApi.GerritGroupStatus
	}{
		{name: "group is created", wantStatus: gerritApi.GerritGroupStatus{ID: "new-id", GroupID: "2", Value: helper.StatusOK}},
		{
			name:       "group that exists is updated",
			status:     gerritApi.GerritGroupStatus{ID: "stored-id", GroupID: "1", Value: "test"},
			createErr:  gerritClient.AlreadyExistsError("test"),
			wantStatus: gerritApi.GerritGroupStatus{ID: "stored-id", GroupID: "1", Value: helper.StatusOK},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gerritInstance := createGerrit()
			gerritInstance.Finalizers = []string{metav1.FinalizerDeleteDependents}

			instance := createGerritGroupByOwner(nil)
			instance.Spec = gerritApi.GerritGroupSpec{Name: "developers", Description: "text", VisibleToAll: true}
			instance.Status = tt.status

			clientMock := gerritClientMocks.NewClientInterface(t)
			clientMock.On("CreateGroup", "developers", "text", true).
				Return(&gerritClient.Group{ID: "new-id", GroupID: 2}, tt.createErr).Once()

			if tt.createErr != nil {
				clientMock.On("UpdateGroup", "stored-id", "text", true).Return(nil).Once()
			}

			service := gmock.NewInterface(t)
			service.On("GetRestClient", mock.Anything).Return(clientMock, nil).Once()

			result, got := reconcileGroup(t, service, gerritInstance, instance)

			assert.Equal(t, tt.wantStatus, got.Status)
			assert.Zero(t, result)
			assert.Empty(t, got.Finalizers)
		})
	}
}
