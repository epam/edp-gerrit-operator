package gerrit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritService "github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
)

type readyEnv struct {
	rg     ReconcileGerrit
	client client.Client

	configureErr error
	exposeErr    error
	writeErr     error
	statusWrites int
}

func newReadyEnv(t *testing.T, statusError string) *readyEnv {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	instance := createGerritByStatus(StatusReady)
	instance.Status.Available = true
	instance.Status.Error = statusError

	env := &readyEnv{}
	env.client = fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(instance).WithObjects(instance).
		WithInterceptorFuncs(interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, cl client.Client,
			subResource string, obj client.Object, opts ...client.SubResourceUpdateOption,
		) error {
			env.statusWrites++

			if err := env.writeErr; err != nil {
				env.writeErr = nil

				return err
			}

			return cl.SubResource(subResource).Update(ctx, obj, opts...)
		}}).Build()

	service := &gmock.Interface{}
	service.On("IsDeploymentReady", mock.Anything).Return(true, nil)
	service.On("Configure", mock.Anything, mock.Anything).
		Return(func(context.Context, *gerritApi.Gerrit) error { return env.configureErr })
	service.On("ExposeConfiguration", mock.Anything, mock.Anything).
		Return(func(_ context.Context, instance *gerritApi.Gerrit) *gerritApi.Gerrit {
			if env.exposeErr != nil {
				return nil
			}

			return instance
		}, func(context.Context, *gerritApi.Gerrit) error { return env.exposeErr })

	env.rg = ReconcileGerrit{client: env.client, service: service}

	return env
}

func (e *readyEnv) reconcile() (reconcile.Result, error) {
	return e.rg.Reconcile(context.Background(), reconcile.Request{NamespacedName: nsn})
}

func (e *readyEnv) statusError(t *testing.T) string {
	t.Helper()

	instance := &gerritApi.Gerrit{}
	require.NoError(t, e.client.Get(context.Background(), nsn, instance))
	assert.Equal(t, StatusReady, instance.Status.Status)
	assert.True(t, instance.Status.Available)

	return instance.Status.Error
}

func conflictError() error {
	return k8sErrors.NewConflict(schema.GroupResource{Resource: "gerrits"}, name, errors.New("outdated"))
}

func TestReconcileGerrit_Reconcile_StatusErrorOfSetup(t *testing.T) {
	t.Parallel()

	env := newReadyEnv(t, "")
	env.configureErr = errors.New("refused push")

	for range 2 {
		_, err := env.reconcile()
		require.ErrorIs(t, err, env.configureErr)
		assert.Equal(t, "failed to configure Gerrit: refused push", env.statusError(t))
		assert.Equal(t, 1, env.statusWrites)
	}

	env.configureErr = errors.New("no pod")

	_, err := env.reconcile()
	require.ErrorIs(t, err, env.configureErr)
	assert.Equal(t, "failed to configure Gerrit: no pod", env.statusError(t))

	env.configureErr = nil

	result, err := env.reconcile()
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)
	assert.Empty(t, env.statusError(t))
	assert.Equal(t, 3, env.statusWrites)

	_, err = env.reconcile()
	require.NoError(t, err)
	assert.Equal(t, 3, env.statusWrites)
}

func TestReconcileGerrit_Reconcile_StatusErrorOfExpose(t *testing.T) {
	t.Parallel()

	env := newReadyEnv(t, "failed to configure Gerrit: refused push")
	env.exposeErr = errors.New("no Secret")

	for range 2 {
		result, err := env.reconcile()
		require.NoError(t, err)
		assert.Equal(t, reconcile.Result{RequeueAfter: 10 * time.Second}, result)
		assert.Equal(t, "failed to expose the configuration of Gerrit: no Secret", env.statusError(t))
		assert.Equal(t, 1, env.statusWrites)
	}

	env.exposeErr = nil

	_, err := env.reconcile()
	require.NoError(t, err)
	assert.Empty(t, env.statusError(t))
}

func TestErrorTextPredicate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(instance *gerritApi.Gerrit)
		want   bool
	}{
		{name: "error text", change: func(instance *gerritApi.Gerrit) { instance.Status.Error = "new" }},
		{name: "status", change: func(instance *gerritApi.Gerrit) { instance.Status.Status = StatusFailed }, want: true},
		{
			name: "error text and spec",
			change: func(instance *gerritApi.Gerrit) {
				instance.Status.Error = "new"
				instance.Spec.RestAPIUrl = "new"
			},
			want: true,
		},
		{
			name: "annotation",
			change: func(instance *gerritApi.Gerrit) {
				instance.Annotations = map[string]string{"new": "true"}
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			older := createGerritByStatus(StatusReady)
			older.ResourceVersion = "1"
			older.Status.Error = "old"

			newer := older.DeepCopy()
			newer.ResourceVersion = "2"
			newer.ManagedFields = []metaV1.ManagedFieldsEntry{{Manager: "operator"}}
			tt.change(newer)

			assert.Equal(t, tt.want, errorTextPredicate().Update(event.UpdateEvent{ObjectOld: older, ObjectNew: newer}))
			assert.Equal(t, "2", newer.ResourceVersion)
		})
	}

	instance := createGerritByStatus(StatusReady)
	assert.True(t, errorTextPredicate().Update(event.UpdateEvent{ObjectOld: instance, ObjectNew: instance}), "resync")
	assert.True(t, errorTextPredicate().Create(event.CreateEvent{Object: instance}))
}

func TestReconcileGerrit_Reconcile_NoStatusErrorForOutdatedInstance(t *testing.T) {
	t.Parallel()

	env := newReadyEnv(t, "")
	env.configureErr = conflictError()

	result, err := env.reconcile()
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{RequeueAfter: 10 * time.Second}, result)
	assert.Empty(t, env.statusError(t))
	assert.Zero(t, env.statusWrites)
}

func TestReconcileGerrit_Reconcile_StatusErrorOfUserNotFound(t *testing.T) {
	t.Parallel()

	env := newReadyEnv(t, "")
	env.configureErr = gerritService.UserNotFoundError("no user")

	for range 2 {
		result, err := env.reconcile()
		require.NoError(t, err)
		assert.Equal(t, reconcile.Result{RequeueAfter: time.Minute}, result)
		assert.Equal(t, "failed to configure Gerrit: no user", env.statusError(t))
		assert.Equal(t, 1, env.statusWrites)
	}
}

func TestReconcileGerrit_Reconcile_StatusErrorIsNotStored(t *testing.T) {
	t.Parallel()

	env := newReadyEnv(t, "")
	env.configureErr = errors.New("refused push")
	env.writeErr = conflictError()

	_, err := env.reconcile()
	require.ErrorIs(t, err, env.configureErr)
	assert.Equal(t, "failed to configure Gerrit: refused push", env.statusError(t))

	env.configureErr = errors.New("no pod")
	env.writeErr = assert.AnError

	_, err = env.reconcile()
	require.ErrorIs(t, err, env.configureErr)
	assert.Equal(t, "failed to configure Gerrit: refused push", env.statusError(t))

	env.configureErr = nil
	env.writeErr = assert.AnError

	result, err := env.reconcile()
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{RequeueAfter: 30 * time.Second}, result)
}
