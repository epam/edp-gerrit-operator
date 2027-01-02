package v1

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GerritMergeRequestSpec defines the desired state of GerritMergeRequest.
type GerritMergeRequestSpec struct {
	// OwnerName is the name of Gerrit CR, which should be used to initialize the client.
	// If empty, the operator will get first Gerrit CR from the namespace.
	// +optional
	// +kubebuilder:example:=`gerrit`
	OwnerName string `json:"ownerName"`

	// ProjectName is gerrit project name.
	// The name is a relative path, and a project in a folder has slashes in its name: team/my-project.
	// Refused with an error in the status: an empty name, an absolute path, a path with parent segments that leaves
	// the root of the projects, a name with one of the characters % ? #.
	// +required
	// +kubebuilder:example:=`my-project`
	ProjectName string `json:"projectName"`

	// AuthorName is the name of the user who creates the merge request.
	// +required
	// +kubebuilder:example:=`John Doe`
	AuthorName string `json:"authorName"`

	// AuthorEmail is the email of the user who creates the merge request.
	// +required
	// +kubebuilder:example:=`john.foe@mail.com`
	AuthorEmail string `json:"authorEmail"`

	// TargetBranch is the name of the branch to which the changes should be merged.
	// If changesConfigMap is set and sourceBranch is empty, the targetBranch can be only the default branch (HEAD) of
	// the project. Another branch is refused with an error in the status.
	// Refused with an error in the status: a name that is not a valid branch name, a name with the character %,
	// a reference outside refs/heads/.
	// +optional
	// +kubebuilder:default=master
	// +kubebuilder:example:=master
	TargetBranch string `json:"targetBranch,omitempty"`

	// SourceBranch is the name of the branch from which the changes should be merged.
	// If empty, changesConfigMap should be set. A request with neither of them is refused with an error in the status.
	// A source branch that is already in the target branch gives an error in the status, and no change is created.
	// After new commits in the source branch, the operator tries again within one hour.
	// A source branch that has no common commit with the target branch is merged too.
	// +optional
	// +kubebuilder:example:=new-feature
	SourceBranch string `json:"sourceBranch,omitempty"`

	// CommitMessage is the commit message for the merge request.
	// If empty, the operator will generate the commit message.
	// With sourceBranch, Gerrit removes the lines that start with #.
	// +optional
	// +kubebuilder:example:=`merge new-feature to master`
	CommitMessage string `json:"commitMessage,omitempty"`

	// ChangesConfigMap is the name of the ConfigMap, which contains files contents that should be merged.
	// ConfigMap should contain eny data keys with content in the json
	// format: {"path": "/controllers/user.go", "contents": "some code here"} - to add file
	// or format: {"path": "/controllers/user.go"} - to remove file.
	// An entry that is not JSON, or has a key other than path and contents, is refused with an error in the status, and
	// no change of the ConfigMap is committed.
	// A targetBranch that is not the default branch of the project is refused with an error in the status, if
	// sourceBranch is empty. With sourceBranch, the ConfigMap is not used.
	// If files already exist in the project, they will be overwritten.
	// The path is relative to the project directory, with or without a leading slash. Absent directories are created.
	// A path that is not the path of a project file is refused with an error in the status, and no change of the
	// ConfigMap is committed. Refused: a path that leaves the project directory or goes through a symbolic link,
	// a path in a .git directory, a path in a submodule, a directory, a name that Git does not accept.
	// A ConfigMap that changes nothing in the project gives an error in the status.
	// After a correction of the ConfigMap, the operator tries again within one hour.
	// If empty, sourceBranch should be set.
	// +optional
	// +kubebuilder:example:=`config-map-new-feature`
	ChangesConfigMap string `json:"changesConfigMap,omitempty"`
}

// GerritMergeRequestStatus defines the observed state of GerritMergeRequest.
type GerritMergeRequestStatus struct {
	// +optional
	Value string `json:"value,omitempty"`

	// +optional
	ChangeURL string `json:"changeUrl,omitempty"`

	// +optional
	ChangeID string `json:"changeId,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:storageversion

// GerritMergeRequest is the Schema for the gerrit merge request API.
type GerritMergeRequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GerritMergeRequestSpec   `json:"spec,omitempty"`
	Status GerritMergeRequestStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// GerritMergeRequestList contains a list of GerritMergeRequest.
type GerritMergeRequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []GerritMergeRequest `json:"items"`
}

func (in *GerritMergeRequest) OwnerName() string {
	return in.Spec.OwnerName
}

func (in *GerritMergeRequest) TargetBranch() string {
	if in.Spec.TargetBranch == "" {
		return "master"
	}

	return in.Spec.TargetBranch
}

func (in *GerritMergeRequest) CommitMessage() string {
	if in.Spec.CommitMessage == "" && in.Spec.SourceBranch != "" {
		return fmt.Sprintf("merge %s to %s", in.Spec.SourceBranch, in.TargetBranch())
	} else if in.Spec.CommitMessage == "" && in.Spec.ChangesConfigMap != "" {
		return fmt.Sprintf("merge files contents from config map: %s", in.Spec.ChangesConfigMap)
	}

	return in.Spec.CommitMessage
}

func init() {
	SchemeBuilder.Register(addKnownTypes(&GerritMergeRequest{}, &GerritMergeRequestList{}))
}
