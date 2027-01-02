package helper

import (
	"context"
	coreerrors "errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-logr/logr"
	"github.com/pkg/errors"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritService "github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
)

const (
	platformType           = "PLATFORM_TYPE"
	watchNamespaceEnvVar   = "WATCH_NAMESPACE"
	debugModeEnvVar        = "DEBUG_MODE"
	inClusterNamespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
	DefaultRequeueTime     = 30
)

// GetWatchNamespace returns the namespace the operator should be watching for changes.
func GetWatchNamespace() (string, error) {
	ns, found := os.LookupEnv(watchNamespaceEnvVar)
	if !found {
		return "", fmt.Errorf("%s must be set", watchNamespaceEnvVar)
	}

	return ns, nil
}

// GetDebugMode returns the debug mode value.
func GetDebugMode() (bool, error) {
	mode, found := os.LookupEnv(debugModeEnvVar)
	if !found {
		return false, nil
	}

	b, err := strconv.ParseBool(mode)
	if err != nil {
		return false, fmt.Errorf("failed to parse bool value %q for debug mode: %w", mode, err)
	}

	return b, nil
}

// RunningInCluster check whether the operator is running in cluster or locally.
func RunningInCluster() bool {
	_, err := os.Stat(inClusterNamespacePath)
	return !os.IsNotExist(err)
}

func NewTrue() *bool {
	value := true
	return &value
}

func GetPlatformTypeEnv() string {
	platformType, found := os.LookupEnv(platformType)
	if !found {
		panic("Environment variable PLATFORM_TYPE is not defined")
	}

	return platformType
}

func FileExists(filename string) bool {
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return false
	}

	return !info.IsDir()
}

func SetOwnerReference(child metaV1.Object, parentType metaV1.TypeMeta, parentObject *metaV1.ObjectMeta) {
	var listOwnReference []metaV1.OwnerReference

	ownRef := metaV1.OwnerReference{
		APIVersion:         parentType.APIVersion,
		Kind:               parentType.Kind,
		Name:               parentObject.Name,
		UID:                parentObject.UID,
		BlockOwnerDeletion: NewTrue(),
		Controller:         NewTrue(),
	}

	listOwnReference = append(listOwnReference, ownRef)

	child.SetOwnerReferences(listOwnReference)
}

func IsInstanceOwnerSet(config metaV1.Object) bool {
	ows := config.GetOwnerReferences()
	return len(ows) != 0
}

func FindCROwnerName(ownerName string) *string {
	if ownerName == "" {
		return nil
	}

	own := strings.ToLower(ownerName)

	return &own
}

func GetInstanceOwner(ctx context.Context, k8sClient client.Client, config metaV1.Object) (*gerritApi.Gerrit, error) {
	ows := config.GetOwnerReferences()
	gerritOwner := GetGerritOwner(ows)

	if gerritOwner == nil {
		return nil, coreerrors.New("instance does not have gerrit cr owner references")
	}

	return GetGerritInstance(ctx, k8sClient, &gerritOwner.Name, config.GetNamespace())
}

func GetGerritOwner(references []metaV1.OwnerReference) *metaV1.OwnerReference {
	for _, el := range references {
		if el.Kind == "Gerrit" {
			return &el
		}
	}

	return nil
}

func GetGerritInstance(ctx context.Context, k8sClient client.Client, ownerName *string,
	namespace string,
) (*gerritApi.Gerrit, error) {
	if ownerName == nil {
		var list gerritApi.GerritList

		err := k8sClient.List(ctx, &list, &client.ListOptions{Namespace: namespace})
		if err != nil {
			return nil, errors.Wrap(err, "unable to list gerrits")
		}

		if len(list.Items) == 0 {
			return nil, gerritNotFoundError{cause: errors.New("no root gerrits found")}
		}

		return &list.Items[0], nil
	}

	var gerritInstance gerritApi.Gerrit
	if err := k8sClient.Get(ctx, client.ObjectKey{
		Namespace: namespace,
		Name:      *ownerName,
	}, &gerritInstance); err != nil {
		wrapped := errors.Wrap(err, "unable to get gerrit instance")
		if k8sErrors.IsNotFound(err) {
			return nil, gerritNotFoundError{cause: wrapped}
		}

		return nil, wrapped
	}

	return &gerritInstance, nil
}

func ContainsString(slice []string, s string) bool {
	for _, item := range slice {
		if item == s {
			return true
		}
	}

	return false
}

func RemoveString(slice []string, s string) (result []string) {
	for _, item := range slice {
		if item == s {
			continue
		}

		result = append(result, item)
	}

	return
}

func GetGerritClient(ctx context.Context, cl client.Client, instance client.Object, ownerName string,
	service gerritService.Interface,
) (gerritClient.ClientInterface, error) {
	gerritInstance, err := findGerrit(ctx, cl, instance, ownerName)
	if err != nil {
		return nil, err
	}

	if err := CheckGerritNotInDeletion(gerritInstance); err != nil {
		return nil, err
	}

	return newGerritClient(service, gerritInstance)
}

func newGerritClient(service gerritService.Interface, gerritInstance *gerritApi.Gerrit) (gerritClient.ClientInterface, error) {
	gerritCl, err := service.GetRestClient(gerritInstance)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get rest client")
	}

	return gerritCl, nil
}

func findGerrit(ctx context.Context, cl client.Client, instance client.Object, ownerName string) (*gerritApi.Gerrit, error) {
	isDeleted := !instance.GetDeletionTimestamp().IsZero()
	hasGerritOwner := GetGerritOwner(instance.GetOwnerReferences()) != nil

	if hasGerritOwner || (!isDeleted && IsInstanceOwnerSet(instance)) {
		gerritInstance, err := GetInstanceOwner(ctx, cl, instance)

		return gerritInstance, errors.Wrap(err, "unable to get instance owner")
	}

	gerritInstance, err := GetGerritInstance(ctx, cl, FindCROwnerName(ownerName), instance.GetNamespace())
	if err != nil || isDeleted {
		return gerritInstance, err
	}

	SetOwnerReference(instance, metaV1.TypeMeta{Kind: "Gerrit", APIVersion: gerritApi.GroupVersion.String()}, &gerritInstance.ObjectMeta)

	if err := cl.Update(ctx, instance); err != nil {
		return nil, errors.Wrap(err, "unable to update instance owner refs")
	}

	return gerritInstance, nil
}

// UpdateStatus updates the status of the instance. An instance that does not exist is not an error.
func UpdateStatus(ctx context.Context, k8sClient client.Client, instance client.Object) error {
	err := client.IgnoreNotFound(k8sClient.Status().Update(ctx, instance))

	// Kubernetes 1.33 and older answers with a conflict when the object does not exist.
	isRemoved := !instance.GetDeletionTimestamp().IsZero() && len(instance.GetFinalizers()) == 0
	if isRemoved && k8sErrors.IsConflict(err) {
		return nil
	}

	return err
}

// ReconcileInstance reads the instance, calls reconcileFunc and writes the status that reconcileFunc set.
// An instance that does not exist, or is in deletion without the finalizer, is not reconciled.
func ReconcileInstance(ctx context.Context, k8sClient client.Client, key types.NamespacedName, instance client.Object,
	finalizerName string, log logr.Logger, reconcileFunc func() reconcile.Result,
) (reconcile.Result, error) {
	if err := k8sClient.Get(ctx, key, instance); err != nil {
		if k8sErrors.IsNotFound(err) {
			log.Info("instance not found")
			return reconcile.Result{}, nil
		}

		return reconcile.Result{}, errors.Wrapf(err, "unable to get %s instance", reflect.TypeOf(instance).Elem().Name())
	}

	if !instance.GetDeletionTimestamp().IsZero() && !ContainsString(instance.GetFinalizers(), finalizerName) {
		return reconcile.Result{}, nil
	}

	result := reconcileFunc()

	// The status is written also when the context of the reconcile is done.
	if err := UpdateStatus(context.Background(), k8sClient, instance); err != nil {
		log.Error(err, "unable to update instance status")
	}

	return result, nil
}

func TryToDelete(ctx context.Context, k8sClient client.Client, instance client.Object,
	finalizerName string, deleteFunc func() error,
) error {
	if instance.GetDeletionTimestamp().IsZero() {
		finalizers := instance.GetFinalizers()
		if !ContainsString(finalizers, finalizerName) {
			finalizers = append(finalizers, finalizerName)
			instance.SetFinalizers(finalizers)

			if err := k8sClient.Update(ctx, instance); err != nil {
				return errors.Wrap(err, "unable to update instance finalizer")
			}
		}

		return nil
	}

	if err := deleteFunc(); err != nil {
		return errors.Wrap(err, "unable to perform delete function")
	}

	return removeFinalizer(ctx, k8sClient, instance, finalizerName)
}

func removeFinalizer(ctx context.Context, k8sClient client.Client, instance client.Object, finalizerName string) error {
	finalizers := instance.GetFinalizers()
	finalizers = RemoveString(finalizers, finalizerName)
	instance.SetFinalizers(finalizers)

	if err := k8sClient.Update(ctx, instance); err != nil {
		return errors.Wrap(err, "unable to remove finalizer from instance")
	}

	return nil
}
