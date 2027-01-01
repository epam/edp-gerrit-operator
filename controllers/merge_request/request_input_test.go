package mergerequest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/yaml"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
)

const otherClone = "other/keep.txt"

func addOtherClone(t *testing.T, workDir string) {
	t.Helper()

	file := filepath.Join(workDir, otherClone)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	require.NoError(t, os.WriteFile(file, nil, 0o600))
}

func requireOnlyOtherClone(t *testing.T, workDir string) {
	t.Helper()

	entries, err := os.ReadDir(workDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.FileExists(t, filepath.Join(workDir, otherClone))
}

func TestReconcile_ProjectNameIsRefused(t *testing.T) {
	tests := []struct {
		name        string
		projectName string
	}{
		{name: "parent segment", projectName: "../outside"},
		{name: "parent segments after a folder", projectName: "team/../../outside"},
		{name: "absolute", projectName: "/demo"},
		{name: "empty", projectName: ""},
		{name: "work directory", projectName: "team/.."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newNamedProjectFixture(t, tt.projectName)
			addOtherClone(t, project.workDir)

			status, result := project.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
				ProjectName:  tt.projectName,
				SourceBranch: sourceBranch,
			}, nil)

			assert.Contains(t, status.Value, fmt.Sprintf("projectName is refused: %q", tt.projectName))
			assert.Empty(t, status.ChangeID)
			assert.Equal(t, helper.MaxTimeOut, result.RequeueAfter)

			assert.Nil(t, project.pushedCommit(t))
			project.requireOutsideDirUnchanged(t)
			requireOnlyOtherClone(t, project.workDir)
		})
	}
}

func TestReconcile_ProjectInFolder(t *testing.T) {
	const projectName = "other/team/demo"

	project := newNamedProjectFixture(t, projectName)
	addOtherClone(t, project.workDir)

	status, _ := project.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
		ProjectName:  projectName,
		SourceBranch: sourceBranch,
	}, nil)

	require.Equal(t, StatusNew, status.Value)

	commit := project.pushedCommit(t)
	require.NotNil(t, commit)
	assert.Contains(t, commit.Message, "Change-Id: "+status.ChangeID)

	requireOnlyOtherClone(t, project.workDir)

	siblings, err := os.ReadDir(filepath.Join(project.workDir, filepath.Dir(otherClone)))
	require.NoError(t, err)
	assert.Len(t, siblings, 1)
}

func TestReconcile_AdditionalArguments(t *testing.T) {
	tests := [][]string{
		{},
		{"-q"},
		{"--quiet"},
		{"-v"},
		{"--verbose"},
		{"--no-ff"},
		{"--allow-unrelated-histories"},
		{"-s", "ort"},
		{"-sours"},
		{"--strategy", "resolve"},
		{"--strategy=recursive"},
		{"-X", "theirs"},
		{"-Xours"},
		{"--strategy-option", "find-renames=50%"},
		{"--strategy-option=diff-algorithm=patience"},
		{"-q", "-s", "subtree", "-X", "ignore-space-change", "-X", "renormalize"},
	}

	for _, arguments := range tests {
		t.Run(strings.Join(arguments, " "), func(t *testing.T) {
			project := newProjectFixture(t)

			status, _ := project.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
				ProjectName:         testProject,
				SourceBranch:        sourceBranch,
				AdditionalArguments: arguments,
			}, nil)

			require.Equal(t, StatusNew, status.Value)

			require.Len(t, project.gitClient.mergeOptions, 1)
			assert.Equal(t, arguments, project.gitClient.mergeOptions[0][3:])

			commit := project.pushedCommit(t)
			require.NotNil(t, commit)
			assert.Contains(t, commit.Message, "Change-Id: "+status.ChangeID)
			assert.Len(t, commit.ParentHashes, 2)
		})
	}
}

func TestReconcile_MergeInputIsRefused(t *testing.T) {
	tests := []struct {
		name         string
		targetBranch string
		arguments    []string
		want         string
	}{
		{
			name:      "argument reads a file",
			arguments: []string{"-q", "-F", "message.txt"},
			want:      `additionalArguments is refused: "-F"`,
		},
		{
			name:      "argument is not an option",
			arguments: []string{"origin/feature"},
			want:      `additionalArguments is refused: "origin/feature"`,
		},
		{
			name:      "option is not permitted",
			arguments: []string{"--signoff"},
			want:      `additionalArguments is refused: "--signoff"`,
		},
		{
			name:         "target branch is an option",
			targetBranch: "--detach",
			want:         `targetBranch is refused: "--detach"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			status, result := project.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
				ProjectName:         testProject,
				SourceBranch:        sourceBranch,
				TargetBranch:        tt.targetBranch,
				AdditionalArguments: tt.arguments,
			}, nil)

			assert.Contains(t, status.Value, tt.want)
			assert.Empty(t, status.ChangeID)
			assert.Equal(t, helper.MaxTimeOut, result.RequeueAfter)

			assert.Empty(t, project.gitClient.mergeOptions)
			assert.Nil(t, project.pushedCommit(t))
			assert.NoDirExists(t, project.workDir)
		})
	}
}

func TestReconcile_ConfigMapChangesNothing(t *testing.T) {
	tests := []struct {
		name  string
		files []MRConfigMapFile
	}{
		{name: "contents are in the project", files: []MRConfigMapFile{setFile(existingFile, "old")}},
		{name: "removed file is absent", files: []MRConfigMapFile{removeFile("absent.txt")}},
		{name: "no files"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			status, result := project.reconcile(t, tt.files...)

			assert.Contains(t, status.Value, `config map "changes" changes nothing in the project`)
			assert.Empty(t, status.ChangeID)
			assert.Equal(t, helper.MaxTimeOut, result.RequeueAfter)
			assert.Nil(t, project.pushedCommit(t))
		})
	}
}

func TestReconcile_ExampleConfigMap(t *testing.T) {
	example, err := os.Open("../../deploy-templates/_crd_examples/merge-request.yaml")
	require.NoError(t, err)

	defer func() { _ = example.Close() }()

	var (
		mergeRequest gerritApi.GerritMergeRequest
		changes      coreV1.ConfigMap
	)

	decoder := yaml.NewYAMLOrJSONDecoder(example, 1024)
	require.NoError(t, decoder.Decode(&gerritApi.GerritMergeRequest{}))
	require.NoError(t, decoder.Decode(&mergeRequest))
	require.NoError(t, decoder.Decode(&changes))
	require.Equal(t, changes.Name, mergeRequest.Spec.ChangesConfigMap)

	spec := mergeRequest.Spec
	spec.ChangesConfigMap = changesConfigMap

	project := newNamedProjectFixture(t, spec.ProjectName)

	status, _ := project.reconcileSpec(t, spec, changes.Data)
	require.Equal(t, StatusNew, status.Value)

	commit := project.pushedCommit(t)
	require.NotNil(t, commit)

	file, err := commit.File("txt2.txt")
	require.NoError(t, err)

	content, err := file.Contents()
	require.NoError(t, err)
	assert.Equal(t, "Hello, World!", content)
}
