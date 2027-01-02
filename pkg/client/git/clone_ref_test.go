package git

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	refProject = "All-Projects"
	configRef  = "refs/meta/config"
)

// newRefOrigin serves a project that has configRef and no branch.
func newRefOrigin(t *testing.T) (server *httptest.Server, repository string) {
	t.Helper()
	isolateGit(t)
	t.Setenv("no_proxy", "127.0.0.1")

	root := t.TempDir()
	seed := path.Join(t.TempDir(), "seed")
	repository = path.Join(root, refProject)

	newOrigin(t, seed)

	for _, args := range [][]string{
		{"init", "-q", "--bare", repository},
		{"--git-dir", repository, "symbolic-ref", "HEAD", configRef},
		{"-C", seed, "push", "-q", repository, "HEAD:" + configRef},
	} {
		out, err := exec.Command("git", args...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	return newGitServer(t, root), repository
}

func TestClient_CloneRef(t *testing.T) {
	server, _ := newRefOrigin(t)
	cl := New(server.URL+"/a/", t.TempDir(), "admin", "pass/word")

	_, err := cl.Clone(refProject)
	require.Error(t, err)

	clonePath, err := cl.CloneRef(refProject, configRef)
	require.NoError(t, err)

	content, err := os.ReadFile(path.Join(clonePath, "file.txt"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content))

	gitConfig, err := os.ReadFile(path.Join(clonePath, ".git/config"))
	require.NoError(t, err)
	assert.Contains(t, string(gitConfig), server.URL+"/a/"+refProject)
	assert.NotContains(t, string(gitConfig), "word")

	user := &User{Name: "John Doe", Email: "john@example.com"}
	require.ErrorIs(t, cl.Commit(refProject, "no change", []string{"file.txt"}, user), ErrNothingToCommit)
}

func TestClient_CloneRef_Error(t *testing.T) {
	server, _ := newRefOrigin(t)
	workingDir := t.TempDir()
	cl := New(server.URL+"/a", workingDir, "admin", "secret")

	_, err := cl.CloneRef("../demo", configRef)
	require.ErrorIs(t, err, ErrRefused)

	_, err = cl.CloneRef(refProject, "refs/meta/absent")
	require.ErrorContains(t, err, "refs/meta/absent")

	_, err = cl.CloneRef("absent", configRef)
	require.ErrorContains(t, err, "unable to fetch refs/meta/config")

	file := path.Join(workingDir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	_, err = New(server.URL+"/a", file, "admin", "secret").CloneRef(refProject, configRef)
	require.ErrorContains(t, err, "unable to open working directory")
}

func TestClient_Push_ErrorHasNoCredential(t *testing.T) {
	const password = "pass/word"

	server, repository := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", password)

	_, err := cl.CloneRef(refProject, configRef)
	require.NoError(t, err)

	hook := "#!/bin/sh\necho 'the change is refused: http://admin:pass%2Fword@host/a and " + password + "'\nexit 1\n"
	require.NoError(t, os.WriteFile(path.Join(repository, "hooks/pre-receive"), []byte(hook), 0o700))

	_, err = cl.Push(refProject, "origin", "HEAD:refs/heads/new")
	require.ErrorContains(t, err, "the change is refused: http://host/a and")
	require.ErrorContains(t, err, "[remote rejected]")
	assert.NotContains(t, err.Error(), "pass")
}

// The caller reads the address of the change from the output. The address can have the text of the password.
func TestClient_Push_OutputIsNotChanged(t *testing.T) {
	server, _ := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "Projects")

	_, err := cl.CloneRef(refProject, configRef)
	require.NoError(t, err)

	output, err := cl.Push(refProject, "origin", "HEAD:refs/heads/new")
	require.NoError(t, err)
	assert.Contains(t, output, server.URL+"/a/"+refProject)
	assert.NotContains(t, output, "admin:")
}

// The variable GIT_HTTP_LOW_SPEED_TIME has priority over the time of the client. Without a limit of the client, Git does
// not use it.
func TestClient_CloneRef_ServerDoesNotAnswer(t *testing.T) {
	isolateGit(t)
	t.Setenv("no_proxy", "127.0.0.1")
	t.Setenv("GIT_HTTP_LOW_SPEED_TIME", "1")

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	_, err := New(server.URL+"/a", t.TempDir(), "admin", "secret").CloneRef(refProject, configRef)
	require.ErrorContains(t, err, "Operation too slow")
}
