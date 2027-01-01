package mergerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1 "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
)

const (
	testProject     = "demo"
	testReviewRef   = "refs/for/master"
	existingFile    = "dir/existing.txt"
	outsideLink     = "outside-link"
	outsideContent  = "outside content"
	outsideFileName = "outside.txt"
	submodulePath   = "module"
	sourceBranch    = "feature"
	sourceFile      = "feature.txt"

	changesConfigMap = "changes"

	// outsideDirPath is relative to the clone.
	outsideDirPath = "../../outside"
)

type localGitClient struct {
	*git.Client
	fileChanges  int
	mergeOptions [][]string
}

func (c *localGitClient) Merge(projectName, sourceBranch, targetBranch string, options ...string) error {
	c.mergeOptions = append(c.mergeOptions, options)

	return c.Client.Merge(projectName, sourceBranch, targetBranch, options...)
}

func (c *localGitClient) SetFileContents(projectName, filePath, contents string) error {
	c.fileChanges++

	return c.Client.SetFileContents(projectName, filePath, contents)
}

func (c *localGitClient) RemoveFile(projectName, filePath string) (bool, error) {
	c.fileChanges++

	return c.Client.RemoveFile(projectName, filePath)
}

type projectFixture struct {
	origin     *gogit.Repository
	gitClient  *localGitClient
	workDir    string
	outsideDir string
}

func isolateGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("LC_ALL", "C")

	// Git sets these variables in a hook. They have priority over the directory of a Git command.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
}

func newProjectFixture(t *testing.T) *projectFixture {
	t.Helper()

	return newNamedProjectFixture(t, testProject)
}

func newNamedProjectFixture(t *testing.T, projectName string) *projectFixture {
	t.Helper()
	isolateGit(t)

	root := t.TempDir()
	originRoot, workDir, outsideDir := filepath.Join(root, "remote/origin"), filepath.Join(root, "work"), filepath.Join(root, "outside")
	originDir := filepath.Join(originRoot, projectName)

	require.NoError(t, os.Mkdir(outsideDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outsideDir, outsideFileName), []byte(outsideContent), 0o600))

	origin, err := gogit.PlainInit(originDir, false)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(originDir, "dir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(originDir, "existing.txt"), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(originDir, existingFile), []byte("old"), 0o600))

	require.NoError(t, os.Symlink(outsideDirPath, filepath.Join(originDir, outsideLink)))
	require.NoError(t, os.WriteFile(filepath.Join(originDir, ".gitmodules"),
		[]byte("[submodule \"module\"]\n\tpath = module\n\turl = ../module\n"), 0o600))

	tree, err := origin.Worktree()
	require.NoError(t, err)
	require.NoError(t, tree.AddWithOptions(&gogit.AddOptions{All: true}))

	idx, err := origin.Storer.Index()
	require.NoError(t, err)

	submodule := idx.Add(submodulePath)
	submodule.Mode = filemode.Submodule
	submodule.Hash = plumbing.NewHash("1111111111111111111111111111111111111111")
	require.NoError(t, origin.Storer.SetIndex(idx))

	commitOptions := &gogit.CommitOptions{Author: &object.Signature{Name: "John Doe", Email: "john@example.com"}}

	initCommit, err := tree.Commit("init commit", commitOptions)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(originDir, sourceFile), []byte("feature"), 0o600))

	_, err = tree.Add(sourceFile)
	require.NoError(t, err)

	sourceCommit, err := tree.Commit("add feature", commitOptions)
	require.NoError(t, err)

	require.NoError(t, origin.Storer.SetReference(
		plumbing.NewHashReference(plumbing.NewBranchReferenceName(sourceBranch), sourceCommit)))
	require.NoError(t, origin.Storer.SetReference(
		plumbing.NewHashReference(plumbing.NewBranchReferenceName("master"), initCommit)))

	return &projectFixture{
		origin:     origin,
		gitClient:  &localGitClient{Client: git.New("file://"+originRoot, workDir, "admin", "secret")},
		workDir:    workDir,
		outsideDir: outsideDir,
	}
}

func (f *projectFixture) reconcile(t *testing.T, files ...MRConfigMapFile) (gerritApi.GerritMergeRequestStatus, reconcile.Result) {
	t.Helper()

	data := map[string]string{}

	for i, file := range files {
		change, err := json.Marshal(file)
		require.NoError(t, err)

		data[fmt.Sprintf("change-%d", i)] = string(change)
	}

	return f.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
		ProjectName:      testProject,
		ChangesConfigMap: changesConfigMap,
	}, data)
}

func (f *projectFixture) reconcileSpec(
	t *testing.T, spec gerritApi.GerritMergeRequestSpec, changesData map[string]string,
) (gerritApi.GerritMergeRequestStatus, reconcile.Result) {
	t.Helper()

	spec.AuthorName, spec.AuthorEmail = "John Doe", "john@example.com"

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))
	require.NoError(t, coreV1.AddToScheme(scheme))

	changes := &coreV1.ConfigMap{
		ObjectMeta: metaV1.ObjectMeta{Name: changesConfigMap, Namespace: "ns"},
		Data:       changesData,
	}

	mergeRequest := &gerritApi.GerritMergeRequest{
		ObjectMeta: metaV1.ObjectMeta{Name: "mr", Namespace: "ns"},
		Spec:       spec,
	}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(mergeRequest).
		WithObjects(mergeRequest, changes).Build()

	rec := Reconcile{
		k8sClient: k8sClient,
		log:       commonmock.NewLogr(),
		getGitClient: func(context.Context, gerrit.Child, string) (GitClient, error) {
			return f.gitClient, nil
		},
	}

	key := client.ObjectKeyFromObject(mergeRequest)

	result, err := rec.Reconcile(context.Background(), reconcile.Request{NamespacedName: key})
	require.NoError(t, err)

	var updated gerritApi.GerritMergeRequest
	require.NoError(t, k8sClient.Get(context.Background(), key, &updated))

	return updated.Status, result
}

// pushedCommit returns nil when the review branch does not exist in the origin.
func (f *projectFixture) pushedCommit(t *testing.T) *object.Commit {
	t.Helper()

	ref, err := f.origin.Reference(testReviewRef, false)
	if err != nil {
		require.ErrorIs(t, err, plumbing.ErrReferenceNotFound)
		return nil
	}

	commit, err := f.origin.CommitObject(ref.Hash())
	require.NoError(t, err)

	return commit
}

func (f *projectFixture) requireOutsideDirUnchanged(t *testing.T) {
	t.Helper()

	entries, err := os.ReadDir(f.outsideDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	content, err := os.ReadFile(filepath.Join(f.outsideDir, outsideFileName))
	require.NoError(t, err)
	assert.Equal(t, outsideContent, string(content))
}

func setFile(path, contents string) MRConfigMapFile {
	return MRConfigMapFile{Path: path, Contents: &contents}
}

func removeFile(path string) MRConfigMapFile {
	return MRConfigMapFile{Path: path}
}

func TestReconcile_ConfigMapPathIsRefused(t *testing.T) {
	tests := []struct {
		name   string
		change MRConfigMapFile
	}{
		{name: "set: parent segments, new file", change: setFile(outsideDirPath+"/new.txt", "new")},
		{name: "set: parent segments, existing file", change: setFile(outsideDirPath+"/"+outsideFileName, "new")},
		{name: "remove: parent segments", change: removeFile(outsideDirPath + "/" + outsideFileName)},
		{name: "set: through a symbolic link", change: setFile(outsideLink+"/"+outsideFileName, "new")},
		{name: "remove: through a symbolic link", change: removeFile(outsideLink + "/" + outsideFileName)},
		{name: "set: name that Git does not accept", change: setFile("docs/aux.go", "new")},
		{name: "set: below a submodule", change: setFile(submodulePath+"/new.txt", "new")},
		{name: "remove: below a submodule", change: removeFile(submodulePath + "/new.txt")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			status, result := project.reconcile(t,
				setFile("first.txt", "first"),
				setFile("existing.txt", "changed"),
				tt.change,
				removeFile(existingFile),
				setFile("last.txt", "last"),
			)

			assert.Contains(t, status.Value, fmt.Sprintf("file path is refused: %q", tt.change.Path))
			assert.Empty(t, status.ChangeID)
			assert.Equal(t, helper.MaxTimeOut, result.RequeueAfter)

			assert.Nil(t, project.pushedCommit(t))
			assert.Zero(t, project.gitClient.fileChanges)

			project.requireOutsideDirUnchanged(t)
		})
	}
}

func TestReconcile_ConfigMapSetsFile(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantFile string
	}{
		{name: "existing file", path: existingFile, wantFile: existingFile},
		{name: "leading slash", path: "/dir/user.go", wantFile: "dir/user.go"},
		{name: "parent segments inside the project", path: "dir/../other/../dir/user.go", wantFile: "dir/user.go"},
		{name: "new directory", path: "new/nested/user.go", wantFile: "new/nested/user.go"},
		{name: "file name starts with two dots", path: "..user.go", wantFile: "..user.go"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			status, result := project.reconcile(t, setFile(tt.path, "some code"))

			require.Equal(t, StatusNew, status.Value)
			assert.Equal(t, time.Second*helper.DefaultRequeueTime, result.RequeueAfter)

			commit := project.pushedCommit(t)
			require.NotNil(t, commit)

			file, err := commit.File(tt.wantFile)
			require.NoError(t, err)

			content, err := file.Contents()
			require.NoError(t, err)
			assert.Equal(t, "some code", content)

			stats, err := commit.Stats()
			require.NoError(t, err)
			require.Len(t, stats, 1)
			assert.Equal(t, tt.wantFile, stats[0].Name)
		})
	}
}

func TestReconcile_ConfigMapRemovesFile(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantFile string
	}{
		{name: "no leading slash", path: existingFile, wantFile: existingFile},
		{name: "leading slash", path: "/" + existingFile, wantFile: existingFile},
		{name: "symbolic link", path: outsideLink, wantFile: outsideLink},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			status, _ := project.reconcile(t, removeFile(tt.path), removeFile("absent-dir/absent.txt"))

			require.Equal(t, StatusNew, status.Value)

			commit := project.pushedCommit(t)
			require.NotNil(t, commit)

			tree, err := commit.Tree()
			require.NoError(t, err)
			assert.Len(t, tree.Entries, 4, "one of the five entries of the project is removed")

			_, err = tree.FindEntry(tt.wantFile)
			require.Error(t, err)

			assert.FileExists(t, filepath.Join(project.outsideDir, outsideFileName))
		})
	}
}
