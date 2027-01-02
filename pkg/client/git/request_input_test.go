package git

import (
	"fmt"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Clone_ProjectNameIsRefused(t *testing.T) {
	for _, projectName := range []string{
		"", ".", "/", "..", "/demo", "../demo", "team/..", "team/../../demo", "team/../..",
		"%2e%2e/demo", "demo?a=b", "demo#a", "demo\n",
	} {
		t.Run(fmt.Sprintf("%q", projectName), func(t *testing.T) {
			root := t.TempDir()
			workingDir := path.Join(root, "work")
			cl := New("file://"+root, workingDir, "", "")

			_, err := cl.Clone(projectName)
			require.ErrorIs(t, err, ErrRefused)
			require.ErrorContains(t, err, fmt.Sprintf("projectName is refused: %q", projectName))
			assert.NoDirExists(t, workingDir)
		})
	}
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

func newOrigin(t *testing.T, dir string) {
	t.Helper()

	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path.Join(dir, "file.txt"), []byte("old"), 0o600))

	tree, err := repo.Worktree()
	require.NoError(t, err)

	_, err = tree.Add("file.txt")
	require.NoError(t, err)

	_, err = tree.Commit("init commit", &git.CommitOptions{
		Author: &object.Signature{Name: "John Doe", Email: "john@example.com"},
	})
	require.NoError(t, err)
}

func TestClient_RemoveClone(t *testing.T) {
	root := t.TempDir()
	originRoot, workingDir, outsideDir := path.Join(root, "origin"), path.Join(root, "work"), path.Join(root, "outside")

	longName := strings.Repeat("n", 200)
	projects := []string{"team", "team/app", "link/app", "..app", "team app", longName + "/" + longName, longName + "/" + longName + "/app"}
	for _, projectName := range projects {
		newOrigin(t, path.Join(originRoot, projectName))
	}

	require.NoError(t, os.Mkdir(workingDir, 0o755))
	require.NoError(t, os.Mkdir(outsideDir, 0o755))
	require.NoError(t, os.WriteFile(path.Join(outsideDir, "outside.txt"), nil, 0o600))
	require.NoError(t, os.Symlink(outsideDir, path.Join(workingDir, "link")))

	cl := New("file://"+originRoot, workingDir, "", "")
	clones := map[string]string{}

	for _, projectName := range projects {
		clonePath, err := cl.Clone(projectName)
		require.NoError(t, err)
		assert.Equal(t, workingDir, path.Dir(clonePath))

		clones[projectName] = clonePath
	}

	for _, projectName := range projects {
		require.NoError(t, cl.RemoveClone(projectName))
		assert.NoDirExists(t, clones[projectName])
		delete(clones, projectName)

		for _, clonePath := range clones {
			assert.FileExists(t, path.Join(clonePath, "file.txt"))
		}
	}

	require.NoError(t, cl.RemoveClone("absent"))

	for _, projectName := range []string{"", ".", ".."} {
		require.Error(t, cl.RemoveClone(projectName))
	}

	outside, err := os.ReadDir(outsideDir)
	require.NoError(t, err)
	assert.Len(t, outside, 1)

	require.Error(t, New("", path.Join(root, "absent"), "", "").RemoveClone("team"))
}

func TestCheckTargetBranch(t *testing.T) {
	for _, name := range []string{"master", "release/1.0", "feature-1", "refs/heads/master", "#1"} {
		require.NoError(t, CheckTargetBranch(name), name)
	}

	for _, name := range []string{"", "HEAD", "-f", "--detach", "--orphan=new", "a b", "a..b", "a:b", "master~1", "master%topic=demo",
		"refs/meta/config", "refs/for/master", "refs/changes/01/1/1", "refs/headsmaster"} {
		err := CheckTargetBranch(name)
		require.ErrorIs(t, err, ErrRefused, name)
		assert.ErrorContains(t, err, fmt.Sprintf("targetBranch is refused: %q", name))
	}
}

func TestClient_Commit_NothingToCommit(t *testing.T) {
	workingDir := t.TempDir()
	newOrigin(t, path.Join(workingDir, "demo"))

	cl := New("", workingDir, "", "")
	require.NoError(t, cl.SetFileContents("demo", "file.txt", "old"))

	err := cl.Commit("demo", "message", []string{"file.txt"}, &User{Name: "John Doe", Email: "john@example.com"})
	require.ErrorIs(t, err, ErrNothingToCommit)
}
