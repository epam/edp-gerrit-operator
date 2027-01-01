package helper

import (
	"context"

	"github.com/pkg/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritService "github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
)

type gerritNotFoundError struct {
	cause error
}

func (e gerritNotFoundError) Error() string {
	return e.cause.Error()
}

func (e gerritNotFoundError) Unwrap() error {
	return e.cause
}

// IsErrGerritNotFound is true only for the Gerrit resource itself. An error of GetGerritClient can also have
// the "not found" of another object in its chain, for example of the admin password Secret.
func IsErrGerritNotFound(err error) bool {
	var notFoundError gerritNotFoundError
	return errors.As(err, &notFoundError)
}

type GerritObject struct {
	Instance      client.Object
	OwnerName     string
	FinalizerName string
	Apply         func(cl gerritClient.ClientInterface) error
	Delete        func(cl gerritClient.ClientInterface) error
}

func ReconcileGerritObject(ctx context.Context, k8sClient client.Client, service gerritService.Interface, obj *GerritObject) error {
	isDeleted := !obj.Instance.GetDeletionTimestamp().IsZero()

	gerritInstance, err := findGerrit(ctx, k8sClient, obj.Instance, obj.OwnerName)
	isGerritInDeletion := err == nil && !gerritInstance.GetDeletionTimestamp().IsZero()

	if isDeleted && (isGerritInDeletion || IsErrGerritNotFound(err)) {
		ctrl.LoggerFrom(ctx).Info("Gerrit resource is gone or in deletion, the object in Gerrit is not removed")

		return removeFinalizer(ctx, k8sClient, obj.Instance, obj.FinalizerName)
	}

	if isGerritInDeletion {
		return errors.Errorf("Gerrit resource %q is in deletion, nothing is written to Gerrit", gerritInstance.Name)
	}

	if err != nil {
		return errors.Wrap(err, "unable to init gerrit client")
	}

	cl, err := newGerritClient(service, gerritInstance)
	if err != nil {
		return errors.Wrap(err, "unable to init gerrit client")
	}

	deleteFunc := func() error {
		if err := obj.Delete(cl); err != nil && !gerritClient.IsErrDoesNotExist(err) {
			return err
		}

		return nil
	}

	// The finalizer comes before Apply: an Apply that fails can leave a part of the object in Gerrit.
	if err := TryToDelete(ctx, k8sClient, obj.Instance, obj.FinalizerName, deleteFunc); err != nil {
		return errors.Wrap(err, "error during TryToDelete")
	}

	if isDeleted {
		return nil
	}

	return obj.Apply(cl)
}
