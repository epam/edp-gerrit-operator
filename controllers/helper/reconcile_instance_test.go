package helper

import (
	"context"
	"testing"
	"time"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
)

func TestReconcileInstance(t *testing.T) {
	t.Parallel()

	const finalizer = "fin1"

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	now := metaV1.NewTime(time.Now())
	serverError := errors.New("server error")
	requeue := reconcile.Result{RequeueAfter: time.Minute}

	tests := []struct {
		name       string
		meta       *metaV1.ObjectMeta
		funcs      interceptor.Funcs
		want       reconcile.Result
		wantErr    string
		wantStatus string
		wantLogErr error
	}{
		{
			name:       "instance is reconciled",
			meta:       &metaV1.ObjectMeta{},
			want:       requeue,
			wantStatus: "done",
		},
		{
			name:       "instance in deletion with the finalizer is reconciled",
			meta:       &metaV1.ObjectMeta{DeletionTimestamp: &now, Finalizers: []string{finalizer}},
			want:       requeue,
			wantStatus: "done",
		},
		{
			name: "instance in deletion without the finalizer",
			meta: &metaV1.ObjectMeta{DeletionTimestamp: &now, Finalizers: []string{"other"}},
		},
		{
			name: "instance does not exist",
		},
		{
			name: "instance is not read",
			meta: &metaV1.ObjectMeta{},
			funcs: interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return serverError
				},
			},
			wantErr: "unable to get GerritProject instance: server error",
		},
		{
			name: "status is not written",
			meta: &metaV1.ObjectMeta{},
			funcs: interceptor.Funcs{
				SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
					return serverError
				},
			},
			want:       requeue,
			wantLogErr: serverError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			key := client.ObjectKey{Namespace: "ns", Name: "app"}
			builder := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&gerritApi.GerritProject{})

			if tt.meta != nil {
				tt.meta.Namespace, tt.meta.Name = key.Namespace, key.Name
				builder.WithObjects(&gerritApi.GerritProject{ObjectMeta: *tt.meta})
			}

			stored := builder.Build()
			logger := commonmock.NewLogr()

			var instance gerritApi.GerritProject

			got, err := ReconcileInstance(context.Background(), interceptor.NewClient(stored, tt.funcs), key, &instance, finalizer, logger,
				func() reconcile.Result {
					instance.Status.Value = "done"
					return requeue
				})
			assert.Equal(t, tt.want, got)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			sink, ok := logger.GetSink().(*commonmock.Logger)
			require.True(t, ok)
			assert.Equal(t, tt.wantLogErr, sink.LastError())

			if tt.meta != nil {
				var updated gerritApi.GerritProject
				require.NoError(t, stored.Get(context.Background(), key, &updated))
				assert.Equal(t, tt.wantStatus, updated.Status.Value)
			}
		})
	}
}
