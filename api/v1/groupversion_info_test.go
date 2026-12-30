package v1

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestAddToScheme(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))

	kinds := []string{
		"Gerrit", "GerritList",
		"GerritGroup", "GerritGroupList",
		"GerritGroupMember", "GerritGroupMemberList",
		"GerritMergeRequest", "GerritMergeRequestList",
		"GerritProject", "GerritProjectList",
		"GerritProjectAccess", "GerritProjectAccessList",
		// Registered by metav1.AddToGroupVersion; clients need it to list and watch.
		"ListOptions", "WatchEvent",
	}

	for _, kind := range kinds {
		assert.True(t, scheme.Recognizes(GroupVersion.WithKind(kind)), kind)
	}
}
