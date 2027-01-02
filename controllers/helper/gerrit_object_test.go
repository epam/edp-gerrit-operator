package helper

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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const (
	testFinalizer = "fin1"
	testNamespace = "ns"
	testGerrit    = "gerrit"
)

func TestReconcileGerritObject(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	gerritOwner := []metaV1.OwnerReference{{APIVersion: gerritApi.GroupVersion.String(), Kind: "Gerrit", Name: testGerrit}}
	otherOwner := []metaV1.OwnerReference{{APIVersion: "v1", Kind: "ConfigMap", Name: "other"}}
	serverError := errors.New("server error")
	secretNotFound := k8sErrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "gerrit-admin-password")

	failGerritRead := interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*gerritApi.Gerrit); ok {
				return serverError
			}

			return cl.Get(ctx, key, obj, opts...)
		},
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return serverError
		},
	}

	failUpdate := interceptor.Funcs{
		Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
			return serverError
		},
	}

	tests := []struct {
		name          string
		deleted       bool
		owners        []metaV1.OwnerReference
		ownerName     string
		noGerrit      bool
		gerritDeleted bool
		funcs         interceptor.Funcs
		restClientErr error
		funcErr       error
		wantCalls     []string
		wantErr       string
		wantFinalizer bool
	}{
		{
			name:          "the finalizer is set before the apply",
			owners:        gerritOwner,
			wantCalls:     []string{"apply with finalizer"},
			wantFinalizer: true,
		},
		{
			name:          "the finalizer stays after an apply that fails",
			owners:        gerritOwner,
			funcErr:       errors.New("status: 503"),
			wantCalls:     []string{"apply with finalizer"},
			wantErr:       "status: 503",
			wantFinalizer: true,
		},
		{
			name:    "no apply without the finalizer",
			owners:  gerritOwner,
			funcs:   failUpdate,
			wantErr: "unable to update instance finalizer: server error",
		},
		{
			name:     "not in deletion, Gerrit resource is gone",
			owners:   gerritOwner,
			noGerrit: true,
			wantErr:  "not found",
		},
		{
			name:     "not in deletion, no owner reference, no Gerrit resource",
			noGerrit: true,
			wantErr:  "no root gerrits found",
		},
		{
			name:          "not in deletion, Gerrit resource is in deletion",
			owners:        gerritOwner,
			gerritDeleted: true,
			wantErr:       `Gerrit resource "gerrit" is in deletion`,
		},
		{
			name:          "not in deletion, no owner reference, Gerrit resource is in deletion",
			gerritDeleted: true,
			wantErr:       `Gerrit resource "gerrit" is in deletion`,
		},
		{
			name:      "in deletion",
			deleted:   true,
			owners:    gerritOwner,
			wantCalls: []string{"delete"},
		},
		{
			name:          "in deletion, the delete fails",
			deleted:       true,
			owners:        gerritOwner,
			funcErr:       errors.New("status: 503"),
			wantCalls:     []string{"delete"},
			wantErr:       "status: 503",
			wantFinalizer: true,
		},
		{
			name:     "in deletion, Gerrit resource is gone",
			deleted:  true,
			owners:   gerritOwner,
			noGerrit: true,
		},
		{
			name:          "in deletion, Gerrit resource is gone, the finalizer is not removed",
			deleted:       true,
			owners:        gerritOwner,
			noGerrit:      true,
			funcs:         failUpdate,
			wantErr:       "unable to remove finalizer from instance: server error",
			wantFinalizer: true,
		},
		{
			name:          "in deletion, Gerrit resource is in deletion",
			deleted:       true,
			owners:        gerritOwner,
			gerritDeleted: true,
		},
		{
			name:          "in deletion, no owner reference, Gerrit resource is in deletion",
			deleted:       true,
			gerritDeleted: true,
		},
		{
			name:          "in deletion, Gerrit resource is in deletion, the finalizer is not removed",
			deleted:       true,
			owners:        gerritOwner,
			gerritDeleted: true,
			funcs:         failUpdate,
			wantErr:       "unable to remove finalizer from instance: server error",
			wantFinalizer: true,
		},
		{
			name:          "in deletion, Gerrit resource is not read",
			deleted:       true,
			owners:        gerritOwner,
			funcs:         failGerritRead,
			wantErr:       "server error",
			wantFinalizer: true,
		},
		{
			name:          "in deletion, no owner reference, Gerrit resources are not read",
			deleted:       true,
			funcs:         failGerritRead,
			wantErr:       "server error",
			wantFinalizer: true,
		},
		{
			name:          "in deletion, the Secret of Gerrit is gone",
			deleted:       true,
			owners:        gerritOwner,
			restClientErr: secretNotFound,
			wantErr:       `"gerrit-admin-password" not found`,
			wantFinalizer: true,
		},
		{
			name:      "in deletion, no owner reference",
			deleted:   true,
			wantCalls: []string{"delete"},
		},
		{
			name:      "in deletion, no owner reference, owner name",
			deleted:   true,
			ownerName: testGerrit,
			wantCalls: []string{"delete"},
		},
		{
			name:      "in deletion, no owner reference, owner name of a Gerrit resource that is gone",
			deleted:   true,
			ownerName: "other",
		},
		{
			name:     "in deletion, no owner reference, no Gerrit resource",
			deleted:  true,
			noGerrit: true,
		},
		{
			name:      "in deletion, owner is not a Gerrit resource",
			deleted:   true,
			owners:    otherOwner,
			wantCalls: []string{"delete"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			key := client.ObjectKey{Namespace: testNamespace, Name: "app"}
			builder := fake.NewClientBuilder().WithScheme(scheme)

			stored := &gerritApi.GerritProject{ObjectMeta: metaV1.ObjectMeta{
				Namespace: key.Namespace, Name: key.Name, OwnerReferences: tt.owners,
			}}

			if tt.deleted {
				stored.Finalizers = []string{testFinalizer}
			}

			if !tt.noGerrit {
				gerrit := &gerritApi.Gerrit{ObjectMeta: metaV1.ObjectMeta{Namespace: testNamespace, Name: testGerrit}}

				if tt.gerritDeleted {
					gerrit.Finalizers = []string{metaV1.FinalizerDeleteDependents}
					gerrit.DeletionTimestamp = &metaV1.Time{Time: time.Now()}
				}

				builder.WithObjects(gerrit)
			}

			cl := builder.WithObjects(stored).Build()

			if tt.deleted {
				require.NoError(t, cl.Delete(ctx, stored))
			}

			var instance gerritApi.GerritProject
			require.NoError(t, cl.Get(ctx, key, &instance))

			restClient := gerritClientMocks.NewClientInterface(t)
			service := &gmock.Interface{}
			service.On("GetRestClient", mock.Anything).Return(restClient, tt.restClientErr)

			var calls []string

			err := ReconcileGerritObject(ctx, interceptor.NewClient(cl, tt.funcs), service, &GerritObject{
				Instance:      &instance,
				OwnerName:     tt.ownerName,
				FinalizerName: testFinalizer,
				Apply: func(got gerritClient.ClientInterface) error {
					assert.Same(t, restClient, got)

					call := "apply without finalizer"

					var current gerritApi.GerritProject
					if assert.NoError(t, cl.Get(ctx, key, &current)) && ContainsString(current.Finalizers, testFinalizer) {
						call = "apply with finalizer"
					}

					calls = append(calls, call)

					return tt.funcErr
				},
				Delete: func(got gerritClient.ClientInterface) error {
					assert.Same(t, restClient, got)

					calls = append(calls, "delete")

					return tt.funcErr
				},
			})

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantCalls, calls)

			if tt.gerritDeleted {
				service.AssertNotCalled(t, "GetRestClient", mock.Anything)
			}

			var got gerritApi.GerritProject

			err = cl.Get(ctx, key, &got)
			if tt.deleted && !tt.wantFinalizer {
				assert.True(t, k8sErrors.IsNotFound(err), "the object is not deleted: %v", err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantFinalizer, ContainsString(got.Finalizers, testFinalizer))
		})
	}
}

func TestIsErrGerritNotFound(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	cl := fake.NewClientBuilder().WithScheme(scheme).Build()
	name := testGerrit

	_, err := GetGerritInstance(context.Background(), cl, &name, testNamespace)
	assert.True(t, IsErrGerritNotFound(errors.Wrap(err, "test")))
	assert.True(t, k8sErrors.IsNotFound(err))

	_, err = GetGerritInstance(context.Background(), cl, nil, testNamespace)
	assert.True(t, IsErrGerritNotFound(err))

	assert.False(t, IsErrGerritNotFound(nil))
	assert.False(t, IsErrGerritNotFound(k8sErrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, name)))
}

func TestGetGerritClient_GerritGone(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	secretNotFound := k8sErrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "gerrit-admin-password")

	tests := []struct {
		name           string
		gerrit         *metaV1.ObjectMeta
		restClientErr  error
		wantErr        string
		wantInDeletion bool
		wantGone       bool
	}{
		{name: "no deletion time", gerrit: &metaV1.ObjectMeta{}},
		{name: "no deletion time, a finalizer", gerrit: &metaV1.ObjectMeta{Finalizers: []string{testFinalizer}}},
		{name: "no deletion time, no password", gerrit: &metaV1.ObjectMeta{}, restClientErr: secretNotFound, wantErr: "unable to get rest client"},
		{
			name:           "in deletion",
			gerrit:         &metaV1.ObjectMeta{Finalizers: []string{testFinalizer}, DeletionTimestamp: &metaV1.Time{Time: time.Now()}},
			wantErr:        `Gerrit resource "gerrit" is in deletion, nothing is written to Gerrit`,
			wantInDeletion: true,
			wantGone:       true,
		},
		{name: "does not exist", wantErr: "no root gerrits found", wantGone: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			instance := &gerritApi.GerritMergeRequest{ObjectMeta: metaV1.ObjectMeta{Namespace: testNamespace, Name: "mr"}}
			builder := fake.NewClientBuilder().WithScheme(scheme).WithObjects(instance)
			service := gmock.NewInterface(t)

			if tt.gerrit != nil {
				tt.gerrit.Namespace, tt.gerrit.Name = testNamespace, testGerrit
				builder.WithObjects(&gerritApi.Gerrit{ObjectMeta: *tt.gerrit})
			}

			if !tt.wantGone {
				service.On("GetRestClient", mock.Anything).Return(gerritClientMocks.NewClientInterface(t), tt.restClientErr).Once()
			}

			_, err := GetGerritClient(context.Background(), builder.Build(), instance, "", service)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantInDeletion, IsErrGerritInDeletion(errors.Wrap(err, "test")))
			assert.Equal(t, tt.wantGone, IsErrGerritGone(errors.Wrap(err, "test")))
		})
	}
}
