package gerrit

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	configRef = "refs/meta/config"

	adminName     = "admin"
	adminPassword = "stored/value"

	accessCall = "POST /a/projects/All-Projects/access"

	initialProjectConfig = "[project]\n\tdescription = initial\n"
	initialGroups        = "# UUID\tGroup Name\n#\nglobal:Project-Owners\tProject Owners\n"

	setupGroups = `global:Change-Owner	Change Owner
ci-tools-id	Continuous Integration Tools
bootstrappers-id	Project Bootstrappers
developers-id	Developers
global:read-only-id	ReadOnly
`

	// labelsConfig is the end of project.config. Gerrit permits a submit only with these requirements.
	labelsConfig = `[label "Code-Review"]
    abbreviation = R
    copyCondition = changekind:TRIVIAL_REBASE OR changekind:NO_CODE_CHANGE OR is:MIN
    function = NoBlock
    value = -2 This shall not be merged
    value = -1 This patch needs further work before it can be merged
    value = 0 No score
    value = +1 Looks good to me, but someone else must approve
    value = +2 Looks good to me, approved
[label "Verified"]
    function = NoBlock
    defaultValue = 0
    value = -1 Fails
    value = 0 No score
    value = +1 Verified
[submit-requirement "Code-Review"]
    description = A change needs the maximum Code-Review vote and no minimum Code-Review vote.
    submittableIf = label:Code-Review=MAX AND -label:Code-Review=MIN
    canOverrideInChildProjects = true
[submit-requirement "Verified"]
    description = A change needs the maximum Verified vote and no minimum Verified vote.
    submittableIf = label:Verified=MAX AND -label:Verified=MIN
    canOverrideInChildProjects = true
`

	// gerritHook refuses a push for the same causes and with the same texts as Gerrit 3.14.
	gerritHook = `#!/bin/sh
read -r old new ref
if [ ! -f granted ]; then
  echo "error: branch $ref:"
  echo "Configuration changes can only be pushed by project owners"
  echo "who also have 'Push' rights on $ref"
  exit 1
fi
for email in $(git show -s --format='%ae %ce' "$new"); do
  if [ "$email" != admin@example.com ]; then
    echo "ERROR: commit: email address $email is not registered in your account"
    exit 1
  fi
done
if git show "$new:project.config" | grep -qE 'MaxWithBlock|copyMinScore|copyAllScores'; then
  echo "ERROR: commit: Value 'MaxWithBlock' of 'label.Verified.function' is not allowed and cannot be set."
  exit 1
fi
`
)

// gitGerrit answers to the REST calls of the setup and serves the All-Projects repository.
type gitGerrit struct {
	url        string
	repository string
	seed       string

	mu         sync.Mutex
	answers    map[string]answer
	calls      []string
	accessBody string
}

func newGitGerrit(t *testing.T, files map[string]string) *gitGerrit {
	t.Helper()

	// Without this, git uses the configuration, the credential helper and the proxy of the developer.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("no_proxy", "127.0.0.1")
	t.Setenv("TMPDIR", t.TempDir())

	// Git sets these variables in a hook. They have priority over the directory of a Git command.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}

	root := t.TempDir()
	seed := t.TempDir()
	g := &gitGerrit{repository: filepath.Join(root, "All-Projects"), seed: seed, answers: allGroups()}
	g.answers[accessCall] = answer{status: http.StatusOK}

	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(seed, name), []byte(content), 0o600))
	}

	runGit(t, "init", "-q", "--bare", g.repository)
	runGit(t, "--git-dir", g.repository, "symbolic-ref", "HEAD", configRef)
	runGit(t, "init", "-q", seed)
	require.NoError(t, g.commitSeed())
	g.setHook(t, gerritHook)

	backend := &cgi.Handler{
		Path: filepath.Join(runGit(t, "--exec-path"), "git-http-backend"),
		Root: "/a",
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + adminName},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if login, password, _ := r.BasicAuth(); login != adminName || password != adminPassword {
			w.Header().Set("WWW-Authenticate", `Basic realm="Gerrit Code Review"`)
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		if strings.HasPrefix(r.URL.Path, "/a/All-Projects/") {
			backend.ServeHTTP(w, r)
			return
		}

		g.serveREST(w, r)
	}))
	t.Cleanup(server.Close)

	g.url = server.URL + "/a/"

	return g
}

func runGit(t *testing.T, args ...string) string {
	t.Helper()

	out, err := gitOutput(args...)
	require.NoError(t, err)

	return out
}

func gitOutput(args ...string) (string, error) {
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %v: %w: %s", args, err, out)
	}

	return strings.TrimSpace(string(out)), nil
}

func gitCommands(commands ...[]string) error {
	for _, args := range commands {
		if _, err := gitOutput(args...); err != nil {
			return err
		}
	}

	return nil
}

// commitSeed stores the files of the seed as a commit of Gerrit, which does not run the hook.
func (g *gitGerrit) commitSeed() error {
	return gitCommands(
		[]string{"-C", g.seed, "add", "."},
		[]string{"-C", g.seed, "-c", "user.name=Gerrit", "-c", "user.email=gerrit@example.com", "commit", "-qm", "Gerrit"},
		[]string{"--git-dir", g.repository, "fetch", "-q", g.seed, "HEAD:" + configRef},
	)
}

// permitPush writes project.config again, as Gerrit does when it changes the rights.
func (g *gitGerrit) permitPush() error {
	err := gitCommands(
		[]string{"-C", g.seed, "fetch", "-q", g.repository, configRef},
		[]string{"-C", g.seed, "reset", "-q", "--hard", "FETCH_HEAD"},
	)
	if err != nil {
		return err
	}

	file := filepath.Join(g.seed, "project.config")

	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}

	if err = os.WriteFile(file, append(content, "# written by Gerrit\n"...), 0o600); err != nil {
		return err
	}

	if err = g.commitSeed(); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(g.repository, "granted"), nil, 0o600)
}

func (g *gitGerrit) setHook(t *testing.T, script string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(g.repository, "hooks/pre-receive"), []byte(script), 0o700))
}

func (g *gitGerrit) serveREST(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()

	call := r.Method + " " + r.URL.EscapedPath()
	g.calls = append(g.calls, call)

	a, ok := g.answers[call]
	if !ok {
		a = answer{status: http.StatusNotFound}
	}

	if call == accessCall && a.status == http.StatusOK {
		body, err := io.ReadAll(r.Body)
		if err == nil {
			err = g.permitPush()
		}

		if err != nil {
			a = answer{status: http.StatusInternalServerError, body: err.Error()}
		}

		g.accessBody = string(body)
	}

	w.WriteHeader(a.status)
	_, _ = io.Copy(w, strings.NewReader(a.body))
}

func (g *gitGerrit) setUp(t *testing.T) error {
	t.Helper()

	err := g.client(t).InitAllProjects()
	assertNoClone(t)

	return err
}

func (g *gitGerrit) hasSetup(t *testing.T) (bool, error) {
	t.Helper()

	hasSetup, err := g.client(t).HasAllProjectsSetup()
	assertNoClone(t)

	return hasSetup, err
}

func (g *gitGerrit) client(t *testing.T) *Client {
	t.Helper()

	cl := &Client{}
	require.NoError(t, cl.InitNewRestClient(nil, g.url, adminName, adminPassword))

	return cl
}

func assertNoClone(t *testing.T) {
	t.Helper()

	left, err := os.ReadDir(os.TempDir())
	require.NoError(t, err)
	assert.Empty(t, left, "the clone stays in the temporary directory")
}

func (g *gitGerrit) git(t *testing.T, args ...string) string {
	t.Helper()

	return runGit(t, append([]string{"--git-dir", g.repository}, args...)...)
}

func (g *gitGerrit) file(t *testing.T, name string) string {
	t.Helper()

	return g.git(t, "show", configRef+":"+name) + "\n"
}

func (g *gitGerrit) commits(t *testing.T) string {
	t.Helper()

	return g.git(t, "rev-list", "--count", configRef)
}

func (g *gitGerrit) requireSetUp(t *testing.T, groups string) {
	t.Helper()

	assert.Equal(t, groups, g.file(t, "groups"))
	assert.Equal(t, projectConfig, g.file(t, "project.config"))
	assert.Equal(t, webhooksConfig, g.file(t, "webhooks.config"))
}

func TestClient_InitAllProjects_NewGerrit(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{
		"project.config": initialProjectConfig,
		"groups":         initialGroups,
		"rules.pl":       "rule\n",
	})

	require.NoError(t, gerrit.setUp(t))

	gerrit.requireSetUp(t, initialGroups+setupGroups)
	assert.Equal(t, "rule\n", gerrit.file(t, "rules.pl"))
	assert.Equal(t, "admin@example.com admin@example.com", gerrit.git(t, "show", "-s", "--format=%ae %ce", configRef))
	assert.Equal(t, "3", gerrit.commits(t))
	assert.JSONEq(t, `{"add":{"refs/meta/config":{"permissions":{"push":{"label":"","rules":{"Administrators":
		{"action":"ALLOW","added":true,"force":false,"max":0,"min":0,"modified":false}}}}}}}`, gerrit.accessBody)
}

func TestClient_InitAllProjects_NoDifference(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig, "groups": initialGroups})

	require.NoError(t, gerrit.setUp(t))
	pushed := gerrit.git(t, "rev-parse", configRef)

	gerrit.calls = nil
	require.NoError(t, gerrit.setUp(t))

	assert.Equal(t, pushed, gerrit.git(t, "rev-parse", configRef))
	assert.NotContains(t, gerrit.calls, accessCall)
}

func TestClient_InitAllProjects_RefusedPush(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig, "groups": initialGroups})
	gerrit.setHook(t, "#!/bin/sh\necho \"ERROR: commit: invalid project.config, "+adminPassword+"\"\nexit 1\n")

	err := gerrit.setUp(t)
	require.ErrorContains(t, err, "unable to push the configuration of All-Projects")
	require.ErrorContains(t, err, "ERROR: commit: invalid project.config")
	require.ErrorContains(t, err, "[remote rejected]")
	assert.NotContains(t, err.Error(), "value")
	assert.Equal(t, "2", gerrit.commits(t))

	gerrit.setHook(t, gerritHook)
	require.NoError(t, gerrit.setUp(t))
	gerrit.requireSetUp(t, initialGroups+setupGroups)
}

// All-Projects can have a label function that Gerrit does not accept in a push.
func TestClient_InitAllProjects_FileOfOlderSetup(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{
		"project.config":  "[label \"Verified\"]\n    function = MaxWithBlock\n    copyMinScore = true\n",
		"groups":          initialGroups + setupGroups,
		"webhooks.config": webhooksConfig,
	})

	require.NoError(t, gerrit.setUp(t))

	gerrit.requireSetUp(t, initialGroups+setupGroups)
}

func TestClient_InitAllProjects_Error(t *testing.T) {
	tests := []struct {
		name    string
		change  func(t *testing.T, gerrit *gitGerrit)
		wantErr string
	}{
		{
			name:    "group is absent",
			change:  func(_ *testing.T, gerrit *gitGerrit) { delete(gerrit.answers, "GET /a/groups/ReadOnly") },
			wantErr: "group ReadOnly is not in Gerrit",
		},
		{
			name: "group read fails",
			change: func(_ *testing.T, gerrit *gitGerrit) {
				gerrit.answers[getBootstrappers] = answer{status: http.StatusInternalServerError}
			},
			wantErr: "failed to get Gerrit group Project Bootstrappers: status 500",
		},
		{
			name: "right is refused",
			change: func(_ *testing.T, gerrit *gitGerrit) {
				gerrit.answers[accessCall] = answer{status: http.StatusForbidden, body: "administrate server not permitted"}
			},
			wantErr: "administrate server not permitted",
		},
		{
			name: "repository is not read",
			change: func(t *testing.T, gerrit *gitGerrit) {
				moved := gerrit.repository + "-moved"
				require.NoError(t, os.Rename(gerrit.repository, moved))

				gerrit.repository = moved
			},
			wantErr: "unable to fetch refs/meta/config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig})
			tt.change(t, gerrit)

			err := gerrit.setUp(t)
			require.ErrorContains(t, err, tt.wantErr)
			assert.NotContains(t, err.Error(), adminPassword)
			assert.Equal(t, "1", gerrit.commits(t))
		})
	}
}

func TestProjectConfig(t *testing.T) {
	t.Parallel()

	assert.True(t, strings.HasSuffix(projectConfig, labelsConfig))
	assert.NotContains(t, projectConfig, `\`)
	assert.Equal(t, 2, strings.Count(projectConfig, "[label "))
	assert.Contains(t, projectConfig, "    createProject = group Project Bootstrappers\n")
}

func TestUpdateGroups(t *testing.T) {
	t.Parallel()

	setup := []groupLine{{uuid: "new-id", name: "Developers"}, {uuid: "global:Change-Owner", name: "Change Owner"}}

	tests := []struct {
		name, groups, want string
	}{
		{name: "file is absent", want: "new-id\tDevelopers\nglobal:Change-Owner\tChange Owner\n"},
		{
			name:   "file of Gerrit has all groups",
			groups: "# UUID      \tGroup Name\n#\nglobal:Change-Owner\tChange Owner\nnew-id      \tDevelopers\nother-id\tOther\n",
			want:   "# UUID      \tGroup Name\n#\nglobal:Change-Owner\tChange Owner\nnew-id      \tDevelopers\nother-id\tOther\n",
		},
		{
			name:   "group was created again",
			groups: "old-id      \tDevelopers\nother-id\tOther\n",
			want:   "other-id\tOther\nnew-id\tDevelopers\nglobal:Change-Owner\tChange Owner\n",
		},
		{
			name:   "group was renamed",
			groups: "new-id\tProgrammers\nglobal:Change-Owner\tChange Owner\n",
			want:   "global:Change-Owner\tChange Owner\nnew-id\tDevelopers\n",
		},
		{
			name:   "last line has no line end",
			groups: "other-id\tOther",
			want:   "other-id\tOther\nnew-id\tDevelopers\nglobal:Change-Owner\tChange Owner\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, updateGroups(tt.groups, setup))
		})
	}
}

func TestClient_HasAllProjectsSetup(t *testing.T) {
	newGerrit := map[string]string{
		"project.config": "[access \"refs/*\"]\n\tread = group Developers\n[label \"Code-Review\"]\n\tvalue = 0 No score\n",
		"groups":         initialGroups + "developers-id\tDevelopers\n",
	}

	tests := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "new Gerrit with a right of a default group", files: newGerrit},
		{
			name:  "setup of this operator",
			files: map[string]string{"project.config": projectConfig, "webhooks.config": webhooksConfig},
			want:  true,
		},
		{
			name:  "setup with no webhooks",
			files: map[string]string{"project.config": "[label \"Verified\"]\n\tfunction = MaxWithBlock\n"},
			want:  true,
		},
		{
			name:  "label removed after the setup",
			files: map[string]string{"project.config": initialProjectConfig, "webhooks.config": webhooksConfig},
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gerrit := newGitGerrit(t, tt.files)
			before := gerrit.git(t, "rev-parse", configRef)

			got, err := gerrit.hasSetup(t)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, before, gerrit.git(t, "rev-parse", configRef))
			assert.Equal(t, []string{getUserCall}, gerrit.calls)
		})
	}
}

func TestClient_HasAllProjectsSetup_CIUserExists(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig})
	gerrit.answers[getUserCall] = answer{status: http.StatusOK}
	require.NoError(t, os.RemoveAll(gerrit.repository))

	got, err := gerrit.hasSetup(t)
	require.NoError(t, err)
	assert.True(t, got)
}

func TestClient_HasAllProjectsSetup_AfterSetup(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig, "groups": initialGroups})

	got, err := gerrit.hasSetup(t)
	require.NoError(t, err)
	assert.False(t, got)

	require.NoError(t, gerrit.setUp(t))

	got, err = gerrit.hasSetup(t)
	require.NoError(t, err)
	assert.True(t, got)
}

func TestClient_HasAllProjectsSetup_Error(t *testing.T) {
	gerrit := newGitGerrit(t, map[string]string{"project.config": initialProjectConfig})
	require.NoError(t, os.RemoveAll(gerrit.repository))

	_, err := gerrit.hasSetup(t)
	require.ErrorContains(t, err, "unable to fetch refs/meta/config")
	assert.NotContains(t, err.Error(), adminPassword)

	gerrit.answers[getUserCall] = answer{status: http.StatusServiceUnavailable}

	_, err = gerrit.hasSetup(t)
	require.ErrorContains(t, err, "Getting edp-ci user failed: status 503")
}
