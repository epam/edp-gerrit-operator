package git

import (
	"os"
	"path"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	commonmock "github.com/epam/edp-common/pkg/mock"
)

const cloneStateProject = "team/demo"

func newCloneStateClient(t *testing.T) (cl *Client, originDir string) {
	t.Helper()
	isolateGit(t)

	root := t.TempDir()
	originDir = path.Join(root, "origin", cloneStateProject)
	newOrigin(t, originDir)

	return New("file://"+path.Join(root, "origin"), path.Join(root, "work"), "admin", "secret"), originDir
}

func TestClient_Clone_ReplacesEarlierClone(t *testing.T) {
	cl, _ := newCloneStateClient(t)

	clonePath, err := cl.Clone(cloneStateProject)
	require.NoError(t, err)
	require.NoError(t, cl.SetFileContents(cloneStateProject, "earlier.txt", "earlier"))

	_, err = cl.Clone(cloneStateProject)
	require.NoError(t, err)
	assert.FileExists(t, path.Join(clonePath, "file.txt"))
	assert.NoFileExists(t, path.Join(clonePath, "earlier.txt"))
}

func TestClient_Clone_WorkingDirectoryIsNotUsable(t *testing.T) {
	workingDir := path.Join(t.TempDir(), "work")
	require.NoError(t, os.WriteFile(workingDir, nil, 0o600))

	_, err := New("", workingDir, "", "").Clone("demo")
	require.ErrorContains(t, err, "unable to open working directory")
}

func TestClient_Push_RemoteIsNotDeleted(t *testing.T) {
	cl, originDir := newCloneStateClient(t)

	logger := &commonmock.Logger{}
	cl.log = cl.log.WithSink(logger)

	clonePath, err := cl.Clone(cloneStateProject)
	require.NoError(t, err)

	// The hook removes the temporary remote, so its delete after the push fails.
	hooksDir := path.Join(clonePath, ".git/hooks")
	require.NoError(t, os.MkdirAll(hooksDir, 0o755))
	require.NoError(t, os.WriteFile(path.Join(hooksDir, "pre-push"),
		[]byte("#!/bin/sh\ngit remote remove \"$1\"\n"), 0o700))

	output, err := cl.Push(cloneStateProject, "origin", "HEAD:refs/for/master")
	require.NoError(t, err)
	assert.Contains(t, output, "refs/for/master")
	require.ErrorIs(t, logger.LastError(), git.ErrRemoteNotFound)

	origin, err := git.PlainOpen(originDir)
	require.NoError(t, err)

	_, err = origin.Reference("refs/for/master", false)
	require.NoError(t, err)
}
