package mergerequest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const changeURLHook = `#!/bin/sh
printf '\rProcessing changes: refs: 1, new: 1\rProcessing changes: refs: 1, new: 1, done    \n\n'
printf 'SUCCESS\n\n  https://gerrit.example.com/c/team/demo/+/8 add file [NEW]\n\n'
`

const refusedHook = `#!/bin/sh
printf '\rProcessing changes: refs: 1\rProcessing changes: refs: 1, done    \n'
echo 'ERROR: commit 3450b97: email address is not registered'
exit 1
`

func (f *projectFixture) setOriginHook(t *testing.T, script string) {
	t.Helper()

	tree, err := f.origin.Worktree()
	require.NoError(t, err)

	hooksDir := filepath.Join(tree.Filesystem.Root(), ".git/hooks")
	require.NoError(t, os.MkdirAll(hooksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(hooksDir, "pre-receive"), []byte(script), 0o700))
}

func TestReconcile_ChangeURLFromPushOutput(t *testing.T) {
	project := newProjectFixture(t)
	project.setOriginHook(t, changeURLHook)

	status, _ := project.reconcile(t, setFile("new.txt", "some code"))

	require.Equal(t, StatusNew, status.Value)
	assert.Equal(t, "https://gerrit.example.com/c/team/demo/+/8", status.ChangeURL)
}

func TestReconcile_RefusedPushInStatus(t *testing.T) {
	project := newProjectFixture(t)
	project.setOriginHook(t, refusedHook)

	status, _ := project.reconcile(t, setFile("new.txt", "some code"))

	assert.Empty(t, status.ChangeID)
	assert.Contains(t, status.Value, "command error on refs/for/master: pre-receive hook declined")
	assert.Contains(t, status.Value, "\nERROR: commit 3450b97: email address is not registered")
}
