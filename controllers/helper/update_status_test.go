package helper

import (
	"context"
	"testing"
	"time"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
)

func TestUpdateStatus(t *testing.T) {
	t.Parallel()

	resource := schema.GroupResource{Group: gerritApi.GroupVersion.Group, Resource: "gerritprojects"}
	notFound := k8sErrors.NewNotFound(resource, "app")
	conflict := k8sErrors.NewConflict(resource, "app", errors.New("UID in precondition"))
	serverError := k8sErrors.NewInternalError(errors.New("server error"))

	now := metaV1.NewTime(time.Now())
	finalizers := []string{"fin1"}

	tests := []struct {
		name      string
		meta      metaV1.ObjectMeta
		updateErr error
		wantErr   error
	}{
		{name: "update passes"},
		{name: "object does not exist", updateErr: notFound},
		{name: "conflict after the last finalizer is removed", meta: metaV1.ObjectMeta{DeletionTimestamp: &now}, updateErr: conflict},
		{name: "conflict of an object that has a finalizer", meta: metaV1.ObjectMeta{DeletionTimestamp: &now, Finalizers: finalizers}, updateErr: conflict, wantErr: conflict},
		{name: "conflict of an object that is not in deletion", updateErr: conflict, wantErr: conflict},
		{name: "server error after the last finalizer is removed", meta: metaV1.ObjectMeta{DeletionTimestamp: &now}, updateErr: serverError, wantErr: serverError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cl := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
				SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
					return tt.updateErr
				},
			}).Build()

			assert.Equal(t, tt.wantErr, UpdateStatus(context.Background(), cl, &gerritApi.GerritProject{ObjectMeta: tt.meta}))
		})
	}
}
