package gerritproject

import (
	"context"
	"testing"
	"time"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

func newTestReconcile(
	t *testing.T, clientMock *gerritClientMocks.ClientInterface, funcs interceptor.Funcs, objects ...client.Object,
) (*Reconcile, client.Client, *commonmock.Logger) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&gerritApi.GerritProject{}).WithObjects(objects...).Build()

	serviceMock := &gmock.Interface{}
	serviceMock.On("GetRestClient", mock.Anything).Return(clientMock, nil)

	logger := commonmock.NewLogr()
	loggerSink, ok := logger.GetSink().(*commonmock.Logger)
	require.True(t, ok)

	return &Reconcile{client: interceptor.NewClient(cl, funcs), log: logger, service: serviceMock}, cl, loggerSink
}

func testGerrit() *gerritApi.Gerrit {
	return &gerritApi.Gerrit{ObjectMeta: metaV1.ObjectMeta{Namespace: "ns", Name: "ger1"}}
}

func gerritInDeletion() *gerritApi.Gerrit {
	instance := testGerrit()
	instance.Finalizers = []string{metaV1.FinalizerDeleteDependents}
	instance.DeletionTimestamp = &metaV1.Time{Time: time.Now()}

	return instance
}

// reconcileDeleted deletes the instance in Kubernetes and runs one reconcile.
// The mock of the Gerrit client fails the test at each call that the test does not expect.
func reconcileDeleted(
	t *testing.T, instance *gerritApi.GerritProject, clientMock *gerritClientMocks.ClientInterface,
) (reconcile.Result, client.Client, *commonmock.Logger) {
	t.Helper()

	rcn, cl, loggerSink := newTestReconcile(t, clientMock, interceptor.Funcs{}, testGerrit(), instance)
	require.NoError(t, cl.Delete(context.Background(), instance))

	result, err := rcn.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(instance)})
	require.NoError(t, err)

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
			instance := &gerritApi.GerritProject{
				ObjectMeta: metaV1.ObjectMeta{Namespace: "ns", Name: "instance", Finalizers: []string{finalizerName}},
				Spec:       gerritApi.GerritProjectSpec{Name: "app"},
			}

			clientMock := gerritClientMocks.NewClientInterface(t)
			clientMock.On("DeleteProject", instance.Spec.Name).Return(tt.deleteErr).Once()

			result, cl, loggerSink := reconcileDeleted(t, instance, clientMock)

			var got gerritApi.GerritProject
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
	instance := &gerritApi.GerritProject{ObjectMeta: metaV1.ObjectMeta{
		Namespace: "ns", Name: "instance", Finalizers: []string{metaV1.FinalizerDeleteDependents},
	}}

	result, _, loggerSink := reconcileDeleted(t, instance, gerritClientMocks.NewClientInterface(t))

	assert.Zero(t, result)
	assert.NoError(t, loggerSink.LastError())
}

func TestReconcile_Reconcile_NoCallToGerrit(t *testing.T) {
	failUpdate := interceptor.Funcs{
		Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
			return errors.New("server error")
		},
	}

	tests := []struct {
		name       string
		deleted    bool
		objects    []client.Object
		funcs      interceptor.Funcs
		wantStatus string
	}{
		{name: "in deletion, Gerrit resource is gone", deleted: true},
		{name: "not in deletion, Gerrit resource is gone", wantStatus: "not found"},
		{name: "in deletion, Gerrit resource is in deletion", deleted: true, objects: []client.Object{gerritInDeletion()}},
		{name: "not in deletion, Gerrit resource is in deletion", objects: []client.Object{gerritInDeletion()}, wantStatus: "is in deletion"},
		{name: "finalizer is not added", objects: []client.Object{testGerrit()}, funcs: failUpdate, wantStatus: "server error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			instance := &gerritApi.GerritProject{
				ObjectMeta: metaV1.ObjectMeta{
					Namespace: "ns", Name: "instance", OwnerReferences: []metaV1.OwnerReference{{Kind: "Gerrit", Name: "ger1"}},
				},
				Spec: gerritApi.GerritProjectSpec{Name: "app"},
			}

			if tt.deleted {
				instance.Finalizers = []string{finalizerName}
			}

			clientMock := gerritClientMocks.NewClientInterface(t)
			rcn, cl, loggerSink := newTestReconcile(t, clientMock, tt.funcs, append(tt.objects, instance)...)
			key := client.ObjectKeyFromObject(instance)

			if tt.deleted {
				require.NoError(t, cl.Delete(ctx, instance))
			}

			result, err := rcn.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			require.NoError(t, err)

			var got gerritApi.GerritProject

			err = cl.Get(ctx, key, &got)
			if tt.wantStatus == "" {
				assert.True(t, k8sErrors.IsNotFound(err), "the object is not deleted: %v", err)
				assert.NoError(t, loggerSink.LastError())
				assert.Zero(t, result)

				return
			}

			require.NoError(t, err)
			assert.Contains(t, got.Status.Value, tt.wantStatus)
			assert.NotZero(t, result.RequeueAfter)
		})
	}
}
