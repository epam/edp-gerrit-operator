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
	// outsideDirPath is relative to the clone.
	outsideDirPath = "../../outside"
)

// localGitClient counts the file changes in the clone.
type localGitClient struct {
	*git.Client
	fileChanges int
}

func (c *localGitClient) SetFileContents(projectName, filePath, contents string) error {
	c.fileChanges++

	return c.Client.SetFileContents(projectName, filePath, contents)
}

func (c *localGitClient) RemoveFile(projectName, filePath string) (bool, error) {
	c.fileChanges++

	return c.Client.RemoveFile(projectName, filePath)
}

// projectFixture is a project with the files existing.txt and dir/existing.txt, and with the symbolic link
// outside-link to outsideDir.
type projectFixture struct {
	origin     *gogit.Repository
	gitClient  *localGitClient
	outsideDir string
}

func newProjectFixture(t *testing.T) *projectFixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	originRoot, workDir, outsideDir := filepath.Join(root, "origin"), filepath.Join(root, "work"), filepath.Join(root, "outside")
	originDir := filepath.Join(originRoot, testProject)

	require.NoError(t, os.Mkdir(outsideDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outsideDir, outsideFileName), []byte(outsideContent), 0o600))

	origin, err := gogit.PlainInit(originDir, false)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(originDir, "dir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(originDir, "existing.txt"), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(originDir, existingFile), []byte("old"), 0o600))

	require.NoError(t, os.Symlink(outsideDirPath, filepath.Join(originDir, outsideLink)))

	tree, err := origin.Worktree()
	require.NoError(t, err)
	require.NoError(t, tree.AddWithOptions(&gogit.AddOptions{All: true}))

	_, err = tree.Commit("init commit", &gogit.CommitOptions{
		Author: &object.Signature{Name: "John Doe", Email: "john@example.com"},
	})
	require.NoError(t, err)

	return &projectFixture{
		origin:     origin,
		gitClient:  &localGitClient{Client: git.New("file://"+originRoot, workDir, "admin", "secret")},
		outsideDir: outsideDir,
	}
}

func (f *projectFixture) reconcile(t *testing.T, files ...MRConfigMapFile) (gerritApi.GerritMergeRequestStatus, reconcile.Result) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))
	require.NoError(t, coreV1.AddToScheme(scheme))

	changes := &coreV1.ConfigMap{
		ObjectMeta: metaV1.ObjectMeta{Name: "changes", Namespace: "ns"},
		Data:       map[string]string{},
	}

	for i, file := range files {
		data, err := json.Marshal(file)
		require.NoError(t, err)

		changes.Data[fmt.Sprintf("change-%d", i)] = string(data)
	}

	mergeRequest := &gerritApi.GerritMergeRequest{
		ObjectMeta: metaV1.ObjectMeta{Name: "mr", Namespace: "ns"},
		Spec: gerritApi.GerritMergeRequestSpec{
			ProjectName:      testProject,
			AuthorName:       "John Doe",
			AuthorEmail:      "john@example.com",
			ChangesConfigMap: changes.Name,
		},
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

			entries, err := os.ReadDir(project.outsideDir)
			require.NoError(t, err)
			require.Len(t, entries, 1)

			content, err := os.ReadFile(filepath.Join(project.outsideDir, outsideFileName))
			require.NoError(t, err)
			assert.Equal(t, outsideContent, string(content))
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
			assert.Len(t, tree.Entries, 2, "one of the three entries of the project is removed")

			_, err = tree.FindEntry(tt.wantFile)
			require.Error(t, err)

			assert.FileExists(t, filepath.Join(project.outsideDir, outsideFileName))
		})
	}
}
