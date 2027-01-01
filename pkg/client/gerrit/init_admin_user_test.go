package gerrit

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	adminBranch     = "refs/users/00/1000000"
	adminGroupRef   = "refs/groups/a9/a93e39619cdb40f6241d5452fda590bfd9a60291"
	externalIDsRef  = "refs/meta/external-ids"
	accountSequence = "refs/sequences/accounts"
	adminExternalID = "b54915000d281bb92f990131b8356c67fa065353"
)

// localPod runs the pod commands on the local host, with the pod paths below root.
type localPod struct {
	platform.PlatformService
	root string
}

func (p localPod) ExecInPod(_, _ string, command []string) (stdout, stderr io.Reader, err error) {
	paths := strings.NewReplacer("/var/gerrit/", p.root+"/var/gerrit/", "/tmp/", p.root+"/tmp/")

	args := make([]string, 0, len(command))
	for _, arg := range command {
		args = append(args, paths.Replace(arg))
	}

	out, err := p.command(args[0], args[1:]...).CombinedOutput()

	return bytes.NewReader(out), bytes.NewReader(nil), err
}

// command keeps the Git configuration and the Git variables of the host away from the test.
func (p localPod) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = []string{"PATH=" + filepath.Join(p.root, "bin") + ":" + os.Getenv("PATH"), "HOME=" + p.root, "GIT_CONFIG_NOSYSTEM=1"}

	return cmd
}

func (p localPod) run(t *testing.T, name string, args ...string) string {
	t.Helper()

	out, err := p.command(name, args...).CombinedOutput()
	require.NoError(t, err, string(out))

	return strings.TrimSpace(string(out))
}

func (p localPod) allUsers() string {
	return filepath.Join(p.root, "var/gerrit/review_site/git/All-Users.git")
}

func (p localPod) git(t *testing.T, args ...string) string {
	t.Helper()

	return p.run(t, "git", append([]string{"--git-dir", p.allUsers()}, args...)...)
}

// newLocalPod creates the All-Users repository of a new Gerrit: the Administrators group and no account.
func newLocalPod(t *testing.T) localPod {
	t.Helper()

	pod := localPod{root: t.TempDir()}
	script := `
set -e
git config --global user.name test
git config --global user.email test@example.com
mkdir -p "$1/tmp" "$1/var/gerrit/review_site/git"
git init -q --bare "$1/var/gerrit/review_site/git/All-Users.git"
git init -q "$1/seed"
git -C "$1/seed" checkout -q --orphan names
printf '[group]\n\tuuid = a93e39619cdb40f6241d5452fda590bfd9a60291\n\tname = Administrators\n' > "$1/seed/note"
printf '[group]\n\tuuid = b37758f7b852b26e80f12f302f7ebae7c91eb8b3\n\tname = Service Users\n' > "$1/seed/other"
git -C "$1/seed" add note other
git -C "$1/seed" commit -qm names
git -C "$1/seed" push -q "$1/var/gerrit/review_site/git/All-Users.git" HEAD:refs/meta/group-names
git -C "$1/seed" checkout -q --orphan group
git -C "$1/seed" rm -qf other
git -C "$1/seed" mv note group.config
git -C "$1/seed" commit -qm group
git -C "$1/seed" push -q "$1/var/gerrit/review_site/git/All-Users.git" HEAD:"$2"
mkdir -p "$1/var/gerrit/review_site/git/All-Users.git/refs/sequences"
`
	pod.run(t, "/bin/sh", "-c", script, "sh", pod.root, adminGroupRef)

	return pod
}

func runInitAdminUser(pod localPod) error {
	return (&Client{}).InitAdminUser(&gerritApi.Gerrit{}, pod, "../../../build/configs/scripts", "gerrit")
}

func initAdminUser(t *testing.T, pod localPod) {
	t.Helper()

	require.NoError(t, runInitAdminUser(pod))
}

func TestClient_InitAdminUser_CreatesAccount(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)

	initAdminUser(t, pod)

	assert.Equal(t, "admin", pod.git(t, "config", "--blob", adminBranch+":account.config", "account.fullName"))
	assert.Equal(t, "account.config\ngroup.config", pod.git(t, "ls-tree", "--name-only", adminBranch))
	assert.Equal(t, "1000000", pod.git(t, "show", adminGroupRef+":members"))
	assert.Equal(t, "1000001", pod.git(t, "cat-file", "-p", accountSequence))
	assert.Equal(t, "1000000", pod.git(t, "config", "--blob", externalIDsRef+":"+adminExternalID,
		"externalId.username:admin.accountId"))
}

func TestClient_InitAdminUser_KeepsExistingAccount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// externalID is the path of the external ID: Gerrit puts it into directories when there are many.
		externalID string
	}{
		{name: "external ID in the root", externalID: adminExternalID},
		{name: "external ID in a directory", externalID: "b5/4915000d281bb92f990131b8356c67fa065353"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pod := newLocalPod(t)
			initAdminUser(t, pod)

			script := `
set -e
REPO="$1/var/gerrit/review_site/git/All-Users.git"
cd "$1/seed"
git fetch -q "$REPO" "$2" && git checkout -q FETCH_HEAD
echo 1000001 >> members
git commit -qam members && git push -q "$REPO" HEAD:"$2"
git fetch -q "$REPO" refs/meta/external-ids && git checkout -q FETCH_HEAD
mkdir -p "$(dirname "$4")"
[ "$3" = "$4" ] || git mv "$3" "$4"
git commit -q --allow-empty -m ids && git push -q "$REPO" HEAD:refs/meta/external-ids
echo 1000002 | git --git-dir="$REPO" hash-object -w --stdin > "$REPO/refs/sequences/accounts"
`
			pod.run(t, "/bin/sh", "-c", script, "sh", pod.root, adminGroupRef, adminExternalID, tt.externalID)

			before := pod.git(t, "show-ref")

			initAdminUser(t, pod)

			assert.Equal(t, before, pod.git(t, "show-ref"))
		})
	}
}

// The init script can stop between two pushes, for example when the pod is deleted.
func TestClient_InitAdminUser_CompletesInterruptedRun(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)
	initAdminUser(t, pod)
	pod.git(t, "update-ref", "-d", externalIDsRef)

	account := pod.git(t, "rev-parse", adminBranch)

	initAdminUser(t, pod)

	assert.Equal(t, account, pod.git(t, "rev-parse", adminBranch))
	assert.Equal(t, "1000000", pod.git(t, "show", adminGroupRef+":members"))
	assert.Equal(t, "1000000", pod.git(t, "config", "--blob", externalIDsRef+":"+adminExternalID,
		"externalId.username:admin.accountId"))
}

func TestClient_InitAdminUser_FailedPush(t *testing.T) {
	t.Parallel()

	for _, ref := range []string{adminGroupRef, adminBranch, externalIDsRef} {
		t.Run(ref, func(t *testing.T) {
			t.Parallel()

			pod := newLocalPod(t)
			lock := filepath.Join(pod.allUsers(), ref+".lock")
			require.NoError(t, os.MkdirAll(filepath.Dir(lock), 0o755))
			require.NoError(t, os.WriteFile(lock, nil, 0o600))

			require.Error(t, runInitAdminUser(pod))
			assert.NotContains(t, pod.git(t, "show-ref"), externalIDsRef)

			require.NoError(t, os.Remove(lock))
			initAdminUser(t, pod)

			assert.Equal(t, "1000000", pod.git(t, "show", adminGroupRef+":members"))
			assert.Equal(t, "admin", pod.git(t, "config", "--blob", adminBranch+":account.config", "account.fullName"))
			assert.Contains(t, pod.git(t, "show-ref"), externalIDsRef)
		})
	}
}

// failingPod fails at the call with the number failAt, counted from 1.
type failingPod struct {
	platform.PlatformService
	failAt int
	calls  int
}

func (p *failingPod) ExecInPod(_, _ string, _ []string) (stdout, stderr io.Reader, err error) {
	p.calls++
	if p.calls == p.failAt {
		return nil, nil, assert.AnError
	}

	return nil, nil, nil
}

func TestClient_InitAdminUser_ExecError(t *testing.T) {
	t.Parallel()

	for failAt, wantErr := range map[int]string{
		1: "Failed to create add-initial-admin-user.sh",
		2: "Failed to add content to add-initial-admin-user.sh",
		3: "Failed to execute add-initial-admin-user.sh",
	} {
		t.Run(wantErr, func(t *testing.T) {
			t.Parallel()

			pod := &failingPod{failAt: failAt}

			err := (&Client{}).InitAdminUser(&gerritApi.Gerrit{}, pod, "../../../build/configs/scripts", "gerrit")
			require.ErrorIs(t, err, assert.AnError)
			assert.ErrorContains(t, err, wantErr)
			assert.Equal(t, failAt, pod.calls)
		})
	}
}

func TestClient_InitAdminUser_NoScript(t *testing.T) {
	t.Parallel()

	pod := &failingPod{}

	err := (&Client{}).InitAdminUser(&gerritApi.Gerrit{}, pod, t.TempDir(), "gerrit")
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Zero(t, pod.calls)
}
