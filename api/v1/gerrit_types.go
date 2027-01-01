package v1

import (
	"fmt"
	"path"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

// GerritSpec defines the desired state of Gerrit.
type GerritSpec struct {
	// RestAPIUrl gerrit http full api url.
	RestAPIUrl string `json:"restAPIUrl,omitempty"`

	// BasePath gerrit http route base path.
	BasePath string `json:"basePath,omitempty"`

	// ExternalURL gerrit full external url.
	ExternalURL string `json:"externalURL,omitempty"`
}

// +kubebuilder:validation:Enum=pending;complete
type AllProjectsSetupState string

const (
	AllProjectsSetupPending  AllProjectsSetupState = "pending"
	AllProjectsSetupComplete AllProjectsSetupState = "complete"
)

// GerritStatus defines the observed state of Gerrit.
type GerritStatus struct {
	ExternalUrl string `json:"externalUrl"`

	// +optional
	Available bool `json:"available,omitempty"`

	// +optional
	LastTimeUpdated metav1.Time `json:"lastTimeUpdated,omitempty"`

	// +optional
	Status string `json:"status,omitempty"`

	// AllProjectsSetup is the state of the setup of the All-Projects project: its groups, access rules and webhooks.
	// pending: the setup started and did not end. The operator runs it again at each reconcile.
	// complete: the setup ended, or Gerrit had its default groups before the operator wrote this field.
	// A complete setup runs again only for a Gerrit with new data.
	// +optional
	AllProjectsSetup AllProjectsSetupState `json:"allProjectsSetup,omitempty"`

	// Error is the text of the last failure of the setup or of the step that exposes the configuration.
	// It is empty after a reconcile with no failure.
	// +optional
	Error string `json:"error,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:storageversion

// Gerrit is the Schema for the gerrits API.
type Gerrit struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GerritSpec   `json:"spec,omitempty"`
	Status GerritStatus `json:"status,omitempty"`
}

func (in *GerritSpec) GetBasePath() string {
	if in.BasePath == "" {
		return spec.GerritRestApiUrlPath
	}

	return fmt.Sprintf("%s/", path.Join(in.BasePath, spec.GerritRestApiUrlPath))
}

// +kubebuilder:object:root=true

// GerritList contains a list of Gerrit.
type GerritList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Gerrit `json:"items"`
}

func init() {
	SchemeBuilder.Register(addKnownTypes(&Gerrit{}, &GerritList{}))
}
