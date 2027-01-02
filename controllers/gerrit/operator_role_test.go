package gerrit

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rbacV1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

const (
	generatedRole     = "../../config/rbac/role.yaml"
	chartTemplates    = "../../deploy-templates/templates/"
	deploymentConfigs = "apps.openshift.io/deploymentconfigs get"
)

// The Roles of the chart are written by hand. The source of their rules is the kubebuilder markers.
func TestOperatorRole_ChartHasRulesOfMarkers(t *testing.T) {
	t.Parallel()

	openshift := rightsOfRole(t, generatedRole)
	require.Contains(t, openshift, deploymentConfigs)

	kubernetes := slices.DeleteFunc(slices.Clone(openshift), func(right string) bool { return right == deploymentConfigs })

	assert.Equal(t, kubernetes, rightsOfRole(t, chartTemplates+"operator_role_kubernetes.yaml"))
	assert.Equal(t, openshift, rightsOfRole(t, chartTemplates+"operator_role_openshift.yaml"))

	for _, right := range openshift {
		assert.NotContains(t, right, "*")
		assert.NotContains(t, right, "/pods")
	}
}

func TestOperatorRole_ChartHasNoBindingToAdmin(t *testing.T) {
	t.Parallel()

	admin := regexp.MustCompile(`(?m)ClusterRole|^\s*name:\s*["']?(cluster-)?admin["']?\s*$`)

	require.NoError(t, filepath.WalkDir(chartTemplates, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		text, err := os.ReadFile(file)
		assert.NotRegexp(t, admin, string(text), file)

		return err
	}))
}

// rightsOfRole returns one sorted entry "group/resource verb" for each right.
func rightsOfRole(t *testing.T, file string) []string {
	t.Helper()

	text, err := os.ReadFile(file)
	require.NoError(t, err)

	lines := slices.DeleteFunc(strings.Split(string(text), "\n"), func(line string) bool {
		return strings.Contains(line, "{{")
	})

	role := rbacV1.Role{}
	require.NoError(t, yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &role))

	var rights []string

	for _, rule := range role.Rules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					rights = append(rights, group+"/"+resource+" "+verb)
				}
			}
		}
	}

	slices.Sort(rights)

	return rights
}
