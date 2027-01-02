package k8s

import (
	"context"
	"fmt"
	"maps"

	"github.com/pkg/errors"
	coreV1Api "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	appsV1Client "k8s.io/client-go/kubernetes/typed/apps/v1"
	coreV1Client "k8s.io/client-go/kubernetes/typed/core/v1"
	networkingClient "k8s.io/client-go/kubernetes/typed/networking/v1"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	platformHelper "github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/helper"
)

const nameKey = "name"

var log = ctrl.Log.WithName("platform")

// K8SService implements platform.Service interface (k8s platform integration).
type K8SService struct {
	Scheme           *runtime.Scheme
	CoreClient       coreV1Client.CoreV1Interface
	appsV1Client     *appsV1Client.AppsV1Client
	networkingClient networkingClient.NetworkingV1Interface
}

// GetExternalEndpoint returns host and scheme of an Ingress.
func (s *K8SService) GetExternalEndpoint(namespace, name string) (string, string, error) {
	ctx := context.Background()

	ingress, err := s.networkingClient.Ingresses(namespace).Get(ctx, name, metaV1.GetOptions{})
	if err != nil {
		if k8sErrors.IsNotFound(err) {
			return "", "", fmt.Errorf("ingress %v in namespace %v not found", name, namespace)
		}

		return "", "", fmt.Errorf("failed to Get Ingress %q: %w", name, err)
	}

	host := ingress.Spec.Rules[0].Host
	scheme := platformHelper.RouteHTTPSScheme

	return host, scheme, nil
}

func (s *K8SService) IsDeploymentReady(gerrit *gerritApi.Gerrit) (bool, error) {
	ctx := context.Background()

	deployment, err := s.appsV1Client.Deployments(gerrit.Namespace).Get(ctx, gerrit.Name, metaV1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("failed to Get Deployment %q: %w", gerrit.Name, err)
	}

	if deployment.Status.UpdatedReplicas == 1 && deployment.Status.AvailableReplicas == 1 {
		return true, nil
	}

	return false, nil
}

// Init process with K8SService instance initialization actions.
func (s *K8SService) Init(config *rest.Config, scheme *runtime.Scheme) error {
	s.Scheme = scheme

	coreClient, err := coreV1Client.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("failed to create k8s coreV1Client: %w", err)
	}

	s.CoreClient = coreClient

	appsClient, err := appsV1Client.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("failed to create k8s AppsV1Client: %w", err)
	}

	s.appsV1Client = appsClient

	netClient, err := networkingClient.NewForConfig(config)
	if err != nil {
		return errors.Wrap(err, "Failed to init extensions V1 client for K8S")
	}

	s.networkingClient = netClient

	return nil
}

// GetSecret return data field of Secret.
func (s *K8SService) GetSecretData(namespace, name string) (map[string][]byte, error) {
	log.V(1).Info("getting secret data", nameKey, name)

	ctx := context.Background()

	secret, err := s.CoreClient.Secrets(namespace).Get(ctx, name, metaV1.GetOptions{})
	if err != nil && k8sErrors.IsNotFound(err) {
		log.Info(fmt.Sprintf("Secret %v in namespace %v not found", name, namespace))

		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("failed to GET secret resorce %q: %w", name, err)
	}

	return secret.Data, nil
}

// CreateSecret creates a new Secret Resource for a Gerrit EDP Component.
func (s *K8SService) CreateSecret(gerrit *gerritApi.Gerrit, secretName string, data map[string][]byte, labels map[string]string) error {
	ctx := context.Background()
	vLog := log.WithValues(nameKey, secretName)
	vLog.Info("creating secret")

	_, err := s.CoreClient.Secrets(gerrit.Namespace).Get(ctx, secretName, metaV1.GetOptions{})
	if err == nil {
		return nil
	}

	if !k8sErrors.IsNotFound(err) {
		return fmt.Errorf("failed to GET secret resorce %q: %w", secretName, err)
	}

	log.Info("Creating a new Secret for Gerrit", nameKey, secretName)

	gerritSecretObject := newGerritSecret(secretName, gerrit.Name, gerrit.Namespace, data)

	maps.Copy(gerritSecretObject.Labels, labels)

	err = controllerutil.SetControllerReference(gerrit, gerritSecretObject, s.Scheme)
	if err != nil {
		return fmt.Errorf("failed to set owner %q (Gerrit resource) as a controller OwnerReference on %q (Gerrit Secret resource): %w", gerrit.Name, gerritSecretObject.Name, err)
	}

	_, err = s.CoreClient.Secrets(gerritSecretObject.Namespace).Create(ctx, gerritSecretObject, metaV1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create gerrit Secret resource %q: %w", gerritSecretObject.Name, err)
	}

	log.Info("Secret has been created", nameKey, gerritSecretObject.Name)

	return nil
}

func newGerritSecret(name, gerritName, namespace string, data map[string][]byte) *coreV1Api.Secret {
	return &coreV1Api.Secret{
		ObjectMeta: metaV1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    platformHelper.GenerateLabels(gerritName),
		},
		Data: data,
		Type: "Opaque",
	}
}
