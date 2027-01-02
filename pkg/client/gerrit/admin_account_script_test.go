package gerrit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	adminBranch     = "refs/users/00/1000000"
	adminGroupRef   = "refs/groups/a9/a93e39619cdb40f6241d5452fda590bfd9a60291"
	externalIDsRef  = "refs/meta/external-ids"
	accountSequence = "refs/sequences/accounts"
	adminExternalID = "b54915000d281bb92f990131b8356c67fa065353"

	initScriptsDir = "/docker-entrypoint-init.d/"
	adminTokenDir  = "/run/secrets/gerrit-admin/"

	testAdminHash  = "bcrypt0:4:AAECAwQFBgcICQoLDA0ODw==:AAECAwQFBgcICQoLDA0ODxAREhMUFRYX"
	otherAdminHash = "bcrypt0:4:other:hash"
)

// localPod is a directory on the local host with the files of a Gerrit pod.
type localPod struct {
	root string
}

// env keeps the Git configuration and the Git variables of the host away from the test.
func (p localPod) env() []string {
	return []string{
		"PATH=" + filepath.Join(p.root, "bin") + ":" + os.Getenv("PATH"), "HOME=" + p.root, "GIT_CONFIG_NOSYSTEM=1",
		"GERRIT_SITE=" + filepath.Join(p.root, "var/gerrit/review_site"), "GERRIT_USER=gerrit2",
	}
}

func (p localPod) shell(t *testing.T, script string, args ...string) *exec.Cmd {
	t.Helper()

	file := filepath.Join(t.TempDir(), "script.sh")
	require.NoError(t, os.WriteFile(file, []byte(script), 0o600))

	cmd := exec.Command("/bin/sh", append([]string{file}, args...)...)
	cmd.Env = p.env()

	return cmd
}

func (p localPod) allUsers() string {
	return filepath.Join(p.root, "var/gerrit/review_site/git/All-Users.git")
}

func (p localPod) git(t *testing.T, args ...string) string {
	t.Helper()

	cmd := exec.Command("git", append([]string{"--git-dir", p.allUsers()}, args...)...)
	cmd.Env = p.env()

	return output(t, cmd)
}

func output(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	return strings.TrimSpace(string(out))
}

// start runs the files of the chart as the entry point of the Gerrit image does.
func (p localPod) start(t *testing.T) (log string, exitCode int) {
	t.Helper()

	entrypoint := `
set -e
for f in "$1"/*; do
  case "$f" in
    *.sh) . "$f" ;;
    *) echo "ignoring $(basename "$f")" ;;
  esac
done
echo "Starting Gerrit..."
`
	cmd := p.shell(t, entrypoint, filepath.Join(p.root, initScriptsDir))
	out, err := cmd.CombinedOutput()
	require.NotNil(t, cmd.ProcessState, "%v", err)

	return string(out), cmd.ProcessState.ExitCode()
}

func (p localPod) startGerrit(t *testing.T) string {
	t.Helper()

	log, exitCode := p.start(t)
	require.Zero(t, exitCode, log)
	require.Contains(t, log, "Starting Gerrit...")

	return log
}

func (p localPod) assertAdminAccount(t *testing.T) {
	t.Helper()

	assert.Equal(t, "admin", p.git(t, "config", "--blob", adminBranch+":account.config", "account.fullName"))
	assert.Equal(t, "admin@example.com",
		p.git(t, "config", "--blob", adminBranch+":account.config", "account.preferredEmail"))
	assert.Equal(t, "1000000", p.git(t, "show", adminGroupRef+":members"))
	assert.Equal(t, "1000001", p.git(t, "cat-file", "-p", accountSequence))

	assert.Equal(t, "externalid.username:admin.accountid=1000000\nexternalid.username:admin.email=admin@example.com",
		p.git(t, "config", "--list", "--blob", externalIDsRef+":"+adminExternalID))

	hash, err := os.ReadFile(p.adminHashFile())
	require.NoError(t, err)
	assert.Equal(t, "token.default.hash="+string(hash),
		p.git(t, "config", "--list", "--blob", adminBranch+":tokens.config"))
}

func (p localPod) adminHashFile() string {
	return filepath.Join(p.root, adminTokenDir, "hash")
}

func (p localPod) mountAdminHash(t *testing.T, hash string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(p.adminHashFile()), 0o755))
	require.NoError(t, os.WriteFile(p.adminHashFile(), []byte(hash), 0o600))
}

// copyInitScripts copies the scripts of the chart into the pod. The paths of the pod directories change in the text.
func (p localPod) copyInitScripts(t *testing.T) {
	t.Helper()

	source := "../../../deploy-templates/files/gerrit-init"
	target := filepath.Join(p.root, initScriptsDir)
	require.NoError(t, os.MkdirAll(target, 0o755))

	entries, err := os.ReadDir(source)
	require.NoError(t, err)

	for _, entry := range entries {
		script, err := os.ReadFile(filepath.Join(source, entry.Name()))
		require.NoError(t, err)

		text := strings.NewReplacer(
			initScriptsDir, target+"/", adminTokenDir, filepath.Join(p.root, adminTokenDir)+"/",
		).Replace(string(script))
		require.NoError(t, os.WriteFile(filepath.Join(target, entry.Name()), []byte(text), 0o600))
	}
}

// newLocalPod creates the All-Users repository of a new Gerrit: the Administrators group and no account.
func newLocalPod(t *testing.T) localPod {
	t.Helper()

	pod := localPod{root: t.TempDir()}
	pod.copyInitScripts(t)
	pod.mountAdminHash(t, testAdminHash)

	script := `
set -e
git config --global user.name test
git config --global user.email test@example.com
mkdir -p "$1/bin"
cat > "$1/bin/su-exec" << 'EOF'
#!/bin/sh
echo "$1" >> "$HOME/su-exec.log"
shift
exec "$@"
EOF
chmod +x "$1/bin/su-exec"
git init -q --bare "$3"
git init -q "$1/seed"
git -C "$1/seed" checkout -q --orphan names
printf '[group]\n\tuuid = a93e39619cdb40f6241d5452fda590bfd9a60291\n\tname = Administrators\n' > "$1/seed/note"
printf '[group]\n\tuuid = b37758f7b852b26e80f12f302f7ebae7c91eb8b3\n\tname = Service Users\n' > "$1/seed/other"
git -C "$1/seed" add note other
git -C "$1/seed" commit -qm names
git -C "$1/seed" push -q "$3" HEAD:refs/meta/group-names
git -C "$1/seed" checkout -q --orphan group
git -C "$1/seed" rm -qf other
git -C "$1/seed" mv note group.config
git -C "$1/seed" commit -qm group
git -C "$1/seed" push -q "$3" HEAD:"$2"
`
	output(t, pod.shell(t, script, pod.root, adminGroupRef, pod.allUsers()))

	return pod
}

func TestAdminAccountScript_NewSite(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)

	log := pod.startGerrit(t)

	assert.Contains(t, log, "admin-account: account 1000000 created")
	assert.Contains(t, log, "ignoring admin-account")
	pod.assertAdminAccount(t)
	assert.NotContains(t, log, testAdminHash)
	assert.Equal(t, "account.config\ntokens.config", pod.git(t, "ls-tree", "--name-only", adminBranch))
	assert.Equal(t, "group.config\nmembers", pod.git(t, "ls-tree", "--name-only", adminGroupRef))

	user, err := os.ReadFile(filepath.Join(pod.root, "su-exec.log"))
	require.NoError(t, err)
	assert.Equal(t, "gerrit2\n", string(user))
}

func TestAdminAccountScript_ExistingAccount(t *testing.T) {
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
			pod.startGerrit(t)

			script := `
set -e
REPO="$5"
cd "$1/seed"
git fetch -q "$REPO" "$2" && git checkout -q FETCH_HEAD
echo 1000001 >> members
git commit -qam members && git push -q "$REPO" HEAD:"$2"
git fetch -q "$REPO" refs/meta/external-ids && git checkout -q FETCH_HEAD
mkdir -p "$(dirname "$4")"
[ "$3" = "$4" ] || git mv "$3" "$4"
git commit -q --allow-empty -m ids && git push -q "$REPO" HEAD:refs/meta/external-ids
git --git-dir="$REPO" update-ref refs/sequences/accounts "$(echo 1000002 | git --git-dir="$REPO" hash-object -w --stdin)"
`
			output(t, pod.shell(t, script, pod.root, adminGroupRef, adminExternalID, tt.externalID, pod.allUsers()))

			before := pod.git(t, "show-ref")

			pod.mountAdminHash(t, otherAdminHash)

			assert.Contains(t, pod.startGerrit(t), "admin-account: the account exists, no change")
			assert.Equal(t, before, pod.git(t, "show-ref"))
		})
	}
}

func TestAdminAccountScript_IncompleteAccount(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)
	pod.startGerrit(t)
	pod.git(t, "update-ref", "-d", externalIDsRef)
	pod.git(t, "update-ref", "-d", accountSequence)

	account := pod.git(t, "rev-parse", adminBranch)

	pod.mountAdminHash(t, otherAdminHash)

	assert.Contains(t, pod.startGerrit(t), "admin-account: account 1000000 created")
	pod.assertAdminAccount(t)
	pod.git(t, "merge-base", "--is-ancestor", account, adminBranch)
}

// The number 1000000 belongs to the first user that logs in to a Gerrit with no account.
func TestAdminAccountScript_OtherAccounts(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)
	script := `
set -e
REPO="$2"
cd "$1/seed"
git checkout -q --orphan ids && git rm -qrf .
printf '[externalId "keycloak-oauth:user"]\n\taccountId = 1000000\n' > 0c8dd0b3e4bd1ba2f1f3cf4c6e1b0a8b2f6e7d10
git add . && git commit -qm ids && git push -q "$REPO" HEAD:refs/meta/external-ids
git checkout -q --orphan user && git rm -qrf .
printf '[account]\n\tfullName = user\n' > account.config
git add . && git commit -qm user && git push -q "$REPO" HEAD:refs/users/00/1000000
`
	output(t, pod.shell(t, script, pod.root, pod.allUsers()))

	before := pod.git(t, "show-ref")

	assert.Contains(t, pod.startGerrit(t), "admin-account: Gerrit has other accounts, the account admin is not made")
	assert.Equal(t, before, pod.git(t, "show-ref"))
}

func TestAdminAccountScript_Failure(t *testing.T) {
	t.Parallel()

	for _, ref := range []string{adminGroupRef, adminBranch, accountSequence, externalIDsRef} {
		t.Run(ref, func(t *testing.T) {
			t.Parallel()

			pod := newLocalPod(t)
			before := pod.git(t, "show-ref")

			lock := filepath.Join(pod.allUsers(), ref+".lock")
			require.NoError(t, os.MkdirAll(filepath.Dir(lock), 0o755))
			require.NoError(t, os.WriteFile(lock, nil, 0o600))

			log, exitCode := pod.start(t)

			assert.Equal(t, 1, exitCode)
			assert.Contains(t, log, ref)
			assert.NotContains(t, log, "Starting Gerrit...")
			assert.Equal(t, before, pod.git(t, "show-ref"))

			require.NoError(t, os.Remove(lock))
			pod.startGerrit(t)
			pod.assertAdminAccount(t)
		})
	}
}

func TestAdminAccountScript_NoAdministrators(t *testing.T) {
	t.Parallel()

	pod := newLocalPod(t)
	pod.git(t, "update-ref", "-d", adminGroupRef)

	before := pod.git(t, "show-ref")

	log, exitCode := pod.start(t)

	assert.Equal(t, 1, exitCode)
	assert.Contains(t, log, "admin-account: no ref of the group Administrators")
	assert.Equal(t, before, pod.git(t, "show-ref"))
}

func TestAdminAccountScript_NoHash(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		change  func(t *testing.T, pod localPod)
		wantLog string
	}{
		{
			name:    "file is absent",
			change:  func(t *testing.T, pod localPod) { require.NoError(t, os.Remove(pod.adminHashFile())) },
			wantLog: "No such file",
		},
		{
			name:    "file is empty",
			change:  func(t *testing.T, pod localPod) { pod.mountAdminHash(t, "") },
			wantLog: "admin-account: the hash of the admin password is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pod := newLocalPod(t)
			tt.change(t, pod)

			before := pod.git(t, "show-ref")

			log, exitCode := pod.start(t)

			assert.Equal(t, 1, exitCode)
			assert.Contains(t, log, tt.wantLog)
			assert.Equal(t, before, pod.git(t, "show-ref"))
		})
	}
}
