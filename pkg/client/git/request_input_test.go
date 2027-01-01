package git

import (
	"fmt"
	"os"
	"os/exec"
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

func TestCheckMergeArguments_Permitted(t *testing.T) {
	tests := [][]string{nil}

	for _, flag := range []string{"-q", "--quiet", "-v", "--verbose", "--no-ff", "--allow-unrelated-histories"} {
		tests = append(tests, []string{flag})
	}

	for _, strategy := range []string{"ort", "recursive", "resolve", "ours", "subtree"} {
		tests = append(tests, valueForms("-s", "--strategy", strategy)...)
	}

	for _, option := range []string{
		"ours", "theirs", "subtree", "patience", "histogram",
		"diff-algorithm=histogram", "diff-algorithm=minimal", "diff-algorithm=myers", "diff-algorithm=patience",
		"ignore-space-change", "ignore-all-space", "ignore-space-at-eol", "ignore-cr-at-eol",
		"renormalize", "no-renormalize",
		"no-renames", "find-renames", "find-renames=50", "find-renames=100%", "rename-threshold=50",
	} {
		tests = append(tests, valueForms("-X", "--strategy-option", option)...)
	}

	for _, arguments := range tests {
		t.Run(strings.Join(arguments, " "), func(t *testing.T) {
			require.NoError(t, CheckMergeArguments(arguments))
			require.NoError(t, CheckMergeArguments(append([]string{"-q"}, append(arguments, "-v")...)))
		})
	}
}

func valueForms(shortName, longName, value string) [][]string {
	return [][]string{{shortName, value}, {shortName + value}, {longName, value}, {longName + "=" + value}}
}

func TestCheckMergeArguments_Refused(t *testing.T) {
	tests := []struct {
		arguments []string
		want      string
	}{
		{arguments: []string{"-F", "file"}, want: "-F"},
		{arguments: []string{"-Ffile"}, want: "-Ffile"},
		{arguments: []string{"--file", "file"}, want: "--file"},
		{arguments: []string{"--file=file"}, want: "--file=file"},
		{arguments: []string{"--fil=file"}, want: "--fil=file"},
		{arguments: []string{"-qFfile"}, want: "-qFfile"},
		{arguments: []string{"-qv"}, want: "-qv"},

		{arguments: []string{"-e"}, want: "-e"},
		{arguments: []string{"--edit"}, want: "--edit"},
		{arguments: []string{"-S"}, want: "-S"},
		{arguments: []string{"-Skey"}, want: "-Skey"},
		{arguments: []string{"--gpg-sign=key"}, want: "--gpg-sign=key"},
		{arguments: []string{"--signoff"}, want: "--signoff"},
		{arguments: []string{"-m", "message"}, want: "-m"},

		{arguments: []string{"--ff"}, want: "--ff"},
		{arguments: []string{"--ff-only"}, want: "--ff-only"},
		{arguments: []string{"--squash"}, want: "--squash"},
		{arguments: []string{"--no-commit"}, want: "--no-commit"},
		{arguments: []string{"--abort"}, want: "--abort"},

		{arguments: []string{"--strategy-opt=ours"}, want: "--strategy-opt=ours"},
		{arguments: []string{"--quie"}, want: "--quie"},
		{arguments: []string{"--QUIET"}, want: "--QUIET"},
		{arguments: []string{"--quiet=1"}, want: "--quiet=1"},
		{arguments: []string{"-q "}, want: "-q "},
		{arguments: []string{"-q -v"}, want: "-q -v"},

		{arguments: []string{"-s"}, want: "-s"},
		{arguments: []string{"-q", "--strategy-option"}, want: "--strategy-option"},
		{arguments: []string{"--strategy="}, want: "--strategy="},
		{arguments: []string{"-s=ours"}, want: "-s=ours"},
		{arguments: []string{"-s", "octopus"}, want: "-s octopus"},
		{arguments: []string{"-s", "other"}, want: "-s other"},
		{arguments: []string{"-s", "ours\n"}, want: "-s ours\n"},
		{arguments: []string{"-s", "-F"}, want: "-s -F"},
		{arguments: []string{"-X", "subtree=dir"}, want: "-X subtree=dir"},
		{arguments: []string{"-X", "find-renames=x"}, want: "-X find-renames=x"},
		{arguments: []string{"--strategy-option=index-output=file"}, want: "--strategy-option=index-output=file"},

		{arguments: []string{""}, want: ""},
		{arguments: []string{"-"}, want: "-"},
		{arguments: []string{"--"}, want: "--"},
		{arguments: []string{"-q", "--", "origin/demo"}, want: "--"},
		{arguments: []string{"origin/demo"}, want: "origin/demo"},
		{arguments: []string{"-s", "ours", "ours"}, want: "ours"},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.arguments, " "), func(t *testing.T) {
			err := CheckMergeArguments(tt.arguments)
			require.ErrorIs(t, err, ErrRefused)
			assert.ErrorContains(t, err, fmt.Sprintf("additionalArguments is refused: %q", tt.want))
		})
	}
}

func TestCheckTargetBranch(t *testing.T) {
	for _, name := range []string{"master", "release/1.0", "feature-1", "refs/heads/master", "#1"} {
		require.NoError(t, CheckTargetBranch(name), name)
	}

	for _, name := range []string{"", "HEAD", "-f", "--detach", "--orphan=new", "a b", "a..b", "a:b", "master~1", "master%topic=demo"} {
		err := CheckTargetBranch(name)
		require.ErrorIs(t, err, ErrRefused, name)
		assert.ErrorContains(t, err, fmt.Sprintf("targetBranch is refused: %q", name))
	}
}

func TestClient_Merge_TargetBranch(t *testing.T) {
	isolateGit(t)

	root := t.TempDir()
	originDir := path.Join(root, "origin/demo")
	newOrigin(t, originDir)

	bts, err := exec.Command("git", "-C", originDir, "branch", "release").CombinedOutput()
	require.NoError(t, err, string(bts))

	cl := New("file://"+path.Join(root, "origin"), path.Join(root, "work"), "", "")
	_, err = cl.Clone("demo")
	require.NoError(t, err)

	require.ErrorIs(t, cl.Merge("demo", "origin/master", "release"), ErrNothingToCommit)
	require.ErrorContains(t, cl.Merge("demo", "origin/master", "file.txt"), "invalid reference: file.txt")
}

func TestClient_Commit_NothingToCommit(t *testing.T) {
	workingDir := t.TempDir()
	newOrigin(t, path.Join(workingDir, "demo"))

	cl := New("", workingDir, "", "")
	require.NoError(t, cl.SetFileContents("demo", "file.txt", "old"))

	err := cl.Commit("demo", "message", []string{"file.txt"}, &User{Name: "John Doe", Email: "john@example.com"})
	require.ErrorIs(t, err, ErrNothingToCommit)
}
