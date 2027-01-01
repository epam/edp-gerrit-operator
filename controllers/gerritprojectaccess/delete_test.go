package gerritprojectaccess

import (
	"context"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

// reconcileDeleted deletes the instance in Kubernetes and runs one reconcile.
// The mock of the Gerrit client fails the test at each call that the test does not expect.
func reconcileDeleted(
	t *testing.T, instance *gerritApi.GerritProjectAccess, clientMock *gerritClientMocks.ClientInterface,
) (reconcile.Result, client.Client, *commonmock.Logger) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	g := &gerritApi.Gerrit{ObjectMeta: metaV1.ObjectMeta{Namespace: instance.Namespace, Name: "ger1"}}

	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(instance).WithObjects(g, instance).Build()
	require.NoError(t, cl.Delete(context.Background(), instance))

	serviceMock := &gmock.Interface{}
	serviceMock.On("GetRestClient", g).Return(clientMock, nil)

	logger := commonmock.NewLogr()
	rcn := Reconcile{client: cl, log: logger, service: serviceMock}

	result, err := rcn.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(instance)})
	require.NoError(t, err)

	loggerSink, ok := logger.GetSink().(*commonmock.Logger)
	require.True(t, ok)

	return result, cl, loggerSink
}

func TestReconcile_Reconcile_Delete(t *testing.T) {
	tests := []struct {
		name      string
		deleteErr error
		wantErr   string
	}{
		{name: "project exists"},
		{name: "project is gone", deleteErr: gerritClient.DoesNotExistError("status: 404")},
		{name: "Gerrit fails", deleteErr: errors.New("status: 503"), wantErr: "status: 503"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			instance := &gerritApi.GerritProjectAccess{
				ObjectMeta: metaV1.ObjectMeta{Namespace: "ns", Name: "instance", Finalizers: []string{finalizerName}},
				Spec: gerritApi.GerritProjectAccessSpec{
					ProjectName: "app",
					Parent:      "parent",
					References:  []gerritApi.Reference{{Pattern: "refs/heads/*", PermissionName: "read", GroupName: "devs"}},
				},
				Status: gerritApi.GerritProjectAccessStatus{Created: true},
			}

			clientMock := gerritClientMocks.NewClientInterface(t)
			clientMock.On("DeleteAccessRights", instance.Spec.ProjectName, prepareAccessInfo(instance.Spec.References)).Return(tt.deleteErr).Once()

			result, cl, loggerSink := reconcileDeleted(t, instance, clientMock)

			var got gerritApi.GerritProjectAccess
			err := cl.Get(context.Background(), client.ObjectKeyFromObject(instance), &got)

			if tt.wantErr == "" {
				assert.True(t, k8sErrors.IsNotFound(err), "the object is not deleted: %v", err)
				assert.NoError(t, loggerSink.LastError())
				assert.Zero(t, result)

				return
			}

			require.NoError(t, err)
			assert.Contains(t, got.Finalizers, finalizerName)
			assert.Contains(t, got.Status.Value, tt.wantErr)
			assert.ErrorContains(t, loggerSink.LastError(), tt.wantErr)
			assert.NotZero(t, result.RequeueAfter)
		})
	}
}

func TestReconcile_Reconcile_DeleteWithoutOwnFinalizer(t *testing.T) {
	instance := &gerritApi.GerritProjectAccess{ObjectMeta: metaV1.ObjectMeta{
		Namespace: "ns", Name: "instance", Finalizers: []string{metaV1.FinalizerDeleteDependents},
	}}

	result, _, loggerSink := reconcileDeleted(t, instance, gerritClientMocks.NewClientInterface(t))

	assert.Zero(t, result)
	assert.NoError(t, loggerSink.LastError())
}
