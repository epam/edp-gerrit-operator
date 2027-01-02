package helper

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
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

type gerritInDeletionError struct {
	name string
}

func (e gerritInDeletionError) Error() string {
	return fmt.Sprintf("Gerrit resource %q is in deletion, nothing is written to Gerrit", e.name)
}

func IsErrGerritInDeletion(err error) bool {
	var inDeletionError gerritInDeletionError
	return errors.As(err, &inDeletionError)
}

// IsErrGerritGone is true for a Gerrit resource that does not exist or is in deletion. The delete of a child then makes
// no call to Gerrit: a foreground delete removes the admin password first and waits for the child.
func IsErrGerritGone(err error) bool {
	return IsErrGerritNotFound(err) || IsErrGerritInDeletion(err)
}

func CheckGerritNotInDeletion(gerritInstance *gerritApi.Gerrit) error {
	if gerritInstance.GetDeletionTimestamp().IsZero() {
		return nil
	}

	return gerritInDeletionError{name: gerritInstance.Name}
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
	if err != nil {
		err = errors.Wrap(err, "unable to init gerrit client")
	} else {
		err = CheckGerritNotInDeletion(gerritInstance)
	}

	if isDeleted && IsErrGerritGone(err) {
		ctrl.LoggerFrom(ctx).Info("Gerrit resource is gone or in deletion, the object in Gerrit is not removed")

		return removeFinalizer(ctx, k8sClient, obj.Instance, obj.FinalizerName)
	}

	if err != nil {
		return err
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
