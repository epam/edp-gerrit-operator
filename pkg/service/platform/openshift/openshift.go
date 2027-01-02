package openshift

import (
	"context"
	"fmt"
	"log"
	"os"

	appsV1client "github.com/openshift/client-go/apps/clientset/versioned/typed/apps/v1"
	routeV1Client "github.com/openshift/client-go/route/clientset/versioned/typed/route/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/helpers"
	platformHelper "github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/helper"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform/k8s"
)

// OpenshiftService implements platform.Service interface (OpenShift platform integration).
type OpenshiftService struct {
	k8s.K8SService

	appClient   *appsV1client.AppsV1Client
	routeClient routeV1Client.RouteV1Interface
}

const (
	deploymentTypeEnvName           = "DEPLOYMENT_TYPE"
	deploymentConfigsDeploymentType = "deploymentConfigs"
)

// Init process with OpenshiftService instance initialization actions.
func (s *OpenshiftService) Init(config *rest.Config, scheme *runtime.Scheme) error {
	if err := s.K8SService.Init(config, scheme); err != nil {
		helpers.LogError(err)
		return fmt.Errorf("failed to init k8s client: %w", err)
	}

	appClient, err := appsV1client.NewForConfig(config)
	if err != nil {
		helpers.LogError(err)
		return fmt.Errorf("failed to create AppsV1Client: %w", err)
	}

	s.appClient = appClient

	routeClient, err := routeV1Client.NewForConfig(config)
	if err != nil {
		helpers.LogError(err)
		return fmt.Errorf("failed to create RouteV1Client: %w", err)
	}

	s.routeClient = routeClient

	return nil
}

// GetExternalEndpoint returns host and scheme associated with the object.
func (s *OpenshiftService) GetExternalEndpoint(namespace, name string) (string, string, error) {
	ctx := context.Background()

	route, err := s.routeClient.Routes(namespace).Get(ctx, name, metaV1.GetOptions{})
	if err != nil {
		if k8sErrors.IsNotFound(err) {
			log.Printf("Route %v in namespace %v not found", name, namespace)

			return "", "", fmt.Errorf("failed to find route %q in namespace %q: %w", name, namespace, err)
		}

		return "", "", fmt.Errorf("failed to Get OpenShift route %q: %w", name, err)
	}

	host := route.Spec.Host
	scheme := platformHelper.RouteHTTPScheme

	if route.Spec.TLS.Termination != "" {
		scheme = platformHelper.RouteHTTPSScheme
	}

	return host, scheme, nil
}

func (s *OpenshiftService) IsDeploymentReady(instance *gerritApi.Gerrit) (bool, error) {
	ctx := context.Background()

	if os.Getenv(deploymentTypeEnvName) == deploymentConfigsDeploymentType {
		dc, err := s.appClient.DeploymentConfigs(instance.Namespace).Get(ctx, instance.Name, metaV1.GetOptions{})
		if err != nil {
			return false, fmt.Errorf("failed to Get Gerrit Deployment Config %q: %w", instance.Name, err)
		}

		return dc.Status.UpdatedReplicas == 1 && dc.Status.AvailableReplicas == 1, nil
	}

	ready, err := s.K8SService.IsDeploymentReady(instance)
	if err != nil {
		return false, fmt.Errorf("failed to check  if deployment %q is ready: %w", instance.Name, err)
	}

	return ready, nil
}
