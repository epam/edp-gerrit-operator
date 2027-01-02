package gerrit

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	configRef = "refs/meta/config"

	initialGroups = "# UUID\tGroup Name\n#\nglobal:Project-Owners\tProject Owners\n"

	setupGroups = `global:Change-Owner	Change Owner
ci-tools-id	Continuous Integration Tools
bootstrappers-id	Project Bootstrappers
developers-id	Developers
global:read-only-id	ReadOnly
`
)

type allProjectsPod struct {
	platform.PlatformService
	localPod
}

// ExecInPod runs the command on the local host, with the pod paths below the root of the pod.
func (p allProjectsPod) ExecInPod(_, _ string, command []string) (stdout, stderr io.Reader, err error) {
	paths := strings.NewReplacer("/var/gerrit/", p.root+"/var/gerrit/", "/tmp/", p.root+"/tmp/")

	args := make([]string, 0, len(command))
	for _, arg := range command {
		args = append(args, paths.Replace(arg))
	}

	out, err := p.command(args[0], args[1:]...).CombinedOutput()

	return bytes.NewReader(out), bytes.NewReader(nil), err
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

func newAllProjectsPod(t *testing.T, groups string) allProjectsPod {
	t.Helper()

	pod := allProjectsPod{localPod: localPod{root: t.TempDir()}}
	script := `
set -e
git config --global user.name test
git config --global user.email test@example.com
mkdir -p "$1/tmp" "$1/bin" "$1/var/gerrit/review_site/etc"
printf '[auth]\n\ttype = OAUTH\n' > "$1/var/gerrit/review_site/etc/gerrit.config"
git init -q --bare "$1/var/gerrit/review_site/git/All-Projects.git"
git --git-dir "$1/var/gerrit/review_site/git/All-Projects.git" symbolic-ref HEAD refs/meta/config
git init -q "$1/seed"
printf '[project]\n\tdescription = initial\n' > "$1/seed/project.config"
printf '%s' "$2" > "$1/seed/groups"
git -C "$1/seed" add .
git -C "$1/seed" commit -qm initial
git -C "$1/seed" push -q "$1/var/gerrit/review_site/git/All-Projects.git" HEAD:refs/meta/config
printf '#!/bin/sh\necho 1000:1000\n' > "$1/bin/stat"
cat > "$1/bin/chown" << 'EOF'
#!/bin/sh
echo "$*" >> "$HOME/chown.log"
cp "$HOME/var/gerrit/review_site/etc/gerrit.config" "$HOME/config-at-chown"
EOF
chmod +x "$1/bin/stat" "$1/bin/chown"
`
	pod.run(t, "/bin/sh", "-c", script, "sh", pod.root, groups)

	return pod
}

func (p allProjectsPod) repository() string {
	return filepath.Join(p.root, "var/gerrit/review_site/git/All-Projects.git")
}

func (p allProjectsPod) config(t *testing.T, file string) string {
	t.Helper()

	return p.run(t, "git", "--git-dir", p.repository(), "show", configRef+":"+file)
}

func (p allProjectsPod) assertOwnerRestored(t *testing.T, calls int) {
	t.Helper()

	site := filepath.Join(p.root, "var/gerrit/review_site")
	want := "-R 1000:1000 " + site + "/git/All-Projects.git " + site + "/etc/gerrit.config\n"

	log, err := os.ReadFile(filepath.Join(p.root, "chown.log"))
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat(want, calls), string(log))

	atChown, err := os.ReadFile(filepath.Join(p.root, "config-at-chown"))
	require.NoError(t, err)

	current, err := os.ReadFile(filepath.Join(site, "etc/gerrit.config"))
	require.NoError(t, err)
	assert.Equal(t, string(current), string(atChown))
}

func (p allProjectsPod) refuseUpdates(t *testing.T) (allow func()) {
	t.Helper()

	lock := filepath.Join(p.repository(), configRef+".lock")
	require.NoError(t, os.WriteFile(lock, nil, 0o600))

	return func() { require.NoError(t, os.Remove(lock)) }
}

func runInitAllProjects(t *testing.T, pod allProjectsPod, flushStatus int) error {
	t.Helper()

	answers := allGroups()
	answers[flushCall] = answer{status: flushStatus}

	return newFakeGerrit(t, answers).client().
		InitAllProjects(&gerritApi.Gerrit{}, pod, "../../../build/configs/scripts", "gerrit")
}

func TestClient_InitAllProjects_Script(t *testing.T) {
	t.Parallel()

	pod := newAllProjectsPod(t, initialGroups)

	require.NoError(t, runInitAllProjects(t, pod, http.StatusOK))

	assert.Equal(t, strings.TrimSpace(initialGroups+setupGroups), pod.config(t, "groups"))
	assert.Contains(t, pod.config(t, "project.config"), "createProject = group Project Bootstrappers")
	assert.Contains(t, pod.config(t, "webhooks.config"), `[remote "changemerged"]`)
	assert.Equal(t, "^.*$", pod.run(t, "git", "config", "-f",
		filepath.Join(pod.root, "var/gerrit/review_site/etc/gerrit.config"), "auth.trustedOpenID"))
	pod.assertOwnerRestored(t, 1)
}

func TestClient_InitAllProjects_RefusedPush(t *testing.T) {
	t.Parallel()

	pod := newAllProjectsPod(t, initialGroups)
	allow := pod.refuseUpdates(t)

	require.ErrorContains(t, runInitAllProjects(t, pod, http.StatusOK), "Failed to execute init-all-projects.sh")
	assert.Equal(t, strings.TrimSpace(initialGroups), pod.config(t, "groups"))
	pod.assertOwnerRestored(t, 1)

	allow()
	require.NoError(t, runInitAllProjects(t, pod, http.StatusOK))
	assert.Equal(t, strings.TrimSpace(initialGroups+setupGroups), pod.config(t, "groups"))
	pod.assertOwnerRestored(t, 2)
}

// The script can pass and the cache flush can fail: the next setup runs the script again.
func TestClient_InitAllProjects_SecondRun(t *testing.T) {
	t.Parallel()

	pod := newAllProjectsPod(t, initialGroups)

	require.Error(t, runInitAllProjects(t, pod, http.StatusServiceUnavailable))

	pushed := pod.run(t, "git", "--git-dir", pod.repository(), "rev-parse", configRef)

	require.NoError(t, runInitAllProjects(t, pod, http.StatusOK))

	assert.Equal(t, strings.TrimSpace(initialGroups+setupGroups), pod.config(t, "groups"))
	assert.Equal(t, pushed, pod.run(t, "git", "--git-dir", pod.repository(), "rev-parse", configRef))
	pod.assertOwnerRestored(t, 2)
}

// A group that was created again has a new UUID.
func TestClient_InitAllProjects_ReplacesGroupUUID(t *testing.T) {
	t.Parallel()

	pod := newAllProjectsPod(t, initialGroups+"old-id                                  \tDevelopers\n")

	require.NoError(t, runInitAllProjects(t, pod, http.StatusOK))

	assert.Equal(t, strings.TrimSpace(initialGroups+setupGroups), pod.config(t, "groups"))
}

func TestClient_InitAllProjects_ExecError(t *testing.T) {
	t.Parallel()

	for failAt, wantErr := range map[int]string{
		1: "Failed to create init-all-projects.sh",
		2: "Failed to add content to init-all-projects.sh",
		3: "Failed to execute init-all-projects.sh",
	} {
		t.Run(wantErr, func(t *testing.T) {
			t.Parallel()

			pod := &failingPod{failAt: failAt}

			err := newFakeGerrit(t, allGroups()).client().
				InitAllProjects(&gerritApi.Gerrit{}, pod, newScriptsDir(t), "gerrit")
			require.ErrorIs(t, err, assert.AnError)
			assert.ErrorContains(t, err, wantErr)
			assert.Equal(t, failAt, pod.calls)
		})
	}
}
