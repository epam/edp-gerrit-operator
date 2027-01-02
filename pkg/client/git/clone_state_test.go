package git

import (
	"os"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Clone_ReplacesEarlierClone(t *testing.T) {
	const project = "team/demo"

	isolateGit(t)

	root := t.TempDir()
	newOrigin(t, path.Join(root, "origin", project))

	cl := New("file://"+path.Join(root, "origin"), path.Join(root, "work"), "admin", "secret")

	clonePath, err := cl.Clone(project)
	require.NoError(t, err)
	require.NoError(t, cl.SetFileContents(project, "earlier.txt", "earlier"))

	_, err = cl.Clone(project)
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
