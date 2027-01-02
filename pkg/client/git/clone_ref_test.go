package git

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/pktline"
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

	root := t.TempDir()
	seed := path.Join(t.TempDir(), "seed")
	repository = path.Join(root, refProject)

	newOrigin(t, seed)

	gitOutput(t, "init", "-q", "--bare", repository)
	gitOutput(t, "--git-dir", repository, "symbolic-ref", "HEAD", configRef)
	gitOutput(t, "-C", seed, "push", "-q", repository, "HEAD:"+configRef)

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

const progressHook = `#!/bin/sh
printf '\rProcessing changes: refs: 1\rProcessing changes: refs: 1, done    \n'
`

func writeHook(t *testing.T, repository, script string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path.Join(repository, "hooks/pre-receive"), []byte(script), 0o700))
}

func commitToRef(t *testing.T, cl *Client) string {
	t.Helper()

	clonePath, err := cl.CloneRef(refProject, configRef)
	require.NoError(t, err)
	require.NoError(t, cl.SetFileContents(refProject, "new.txt", "new"))
	require.NoError(t, cl.Commit(refProject, "add file", []string{"new.txt"}, &User{Name: "John Doe", Email: "john@example.com"}))

	return gitOutput(t, "-C", clonePath, "rev-parse", "HEAD")
}

func gitOutput(t *testing.T, args ...string) string {
	t.Helper()

	out, err := exec.Command("git", args...).CombinedOutput()
	require.NoError(t, err, string(out))

	return strings.TrimSpace(string(out))
}

func TestClient_Push_CommitOfRef(t *testing.T) {
	const password = "p@ss/w:rd %2F"

	server, repository := newRefOrigin(t)
	backend := server.Config.Handler
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, got, _ := r.BasicAuth(); user != "admin" || got != password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		backend.ServeHTTP(w, r)
	})

	cl := New(server.URL+"/a", t.TempDir(), "admin", password)
	commit := commitToRef(t, cl)

	output, err := cl.Push(refProject, "origin", "HEAD:"+configRef)
	require.NoError(t, err)
	assert.Empty(t, output)
	assert.Equal(t, commit, gitOutput(t, "--git-dir", repository, "rev-parse", configRef))

	gitConfig, err := os.ReadFile(path.Join(cl.projectPath(refProject), ".git/config"))
	require.NoError(t, err)
	assert.Contains(t, string(gitConfig), "url = "+server.URL+"/a/"+refProject+"\n")
	assert.Equal(t, 1, strings.Count(string(gitConfig), "[remote "))
}

func TestClient_Push_NothingToPush(t *testing.T) {
	server, _ := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "secret")
	commitToRef(t, cl)

	_, err := cl.Push(refProject, "origin", "HEAD:"+configRef)
	require.NoError(t, err)

	_, err = cl.Push(refProject, "origin", "HEAD:"+configRef)
	require.ErrorContains(t, err, "unable to push HEAD:refs/meta/config: already up-to-date")
}

func TestClient_Push_Error(t *testing.T) {
	server, _ := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "secret")

	_, err := cl.Push(refProject, "origin", "HEAD:"+configRef)
	require.EqualError(t, err, "unable to open repository: repository does not exist")

	commitToRef(t, cl)

	_, err = cl.Push(refProject, "absent", "HEAD:"+configRef)
	require.ErrorContains(t, err, "remote not found")

	_, err = cl.Push(refProject, "origin", "absent:"+configRef)
	require.EqualError(t, err, "unable to find the commit of absent: reference not found")
}

func TestClient_Push_ErrorHasNoCredential(t *testing.T) {
	const password = "pass/word"

	server, repository := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", password)
	commitToRef(t, cl)
	writeHook(t, repository, progressHook+
		"echo 'the change is refused: http://admin:pass%2Fword@host/a and "+password+"'\nexit 1\n")

	_, err := cl.Push(refProject, "origin", "HEAD:refs/heads/new")
	require.EqualError(t, err, "unable to push HEAD:refs/heads/new: "+
		"command error on refs/heads/new: pre-receive hook declined\n"+
		"Processing changes: refs: 1, done\n"+
		"the change is refused: http://host/a and ***")
}

func TestClient_Clone_ErrorHasNoCredential(t *testing.T) {
	const password = "pass/word"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.Copy(w, strings.NewReader("no access with "+password+" and pass%2Fword"))
	}))
	t.Cleanup(server.Close)

	cl := New(server.URL+"/a", t.TempDir(), "admin", password)

	_, err := cl.Clone(refProject)
	require.EqualError(t, err, "unable to clone repository: authorization failed: no access with *** and ***")

	_, err = cl.CloneRef(refProject, configRef)
	require.EqualError(t, err, "unable to fetch refs/meta/config: authorization failed: no access with *** and ***")
}

func TestClient_Push_ErrorHasNoCredentialWithSpace(t *testing.T) {
	server, repository := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "secret ")
	commitToRef(t, cl)
	writeHook(t, repository, "#!/bin/sh\necho 'refused: secret '\nexit 1\n")

	_, err := cl.Push(refProject, "origin", "HEAD:"+configRef)
	require.ErrorContains(t, err, "refused: ***")
	assert.NotContains(t, err.Error(), "secret")
}

// The caller reads the address of the change from the output. The address can have the text of the password.
func TestClient_Push_OutputIsNotChanged(t *testing.T) {
	const message = "SUCCESS\n\n  https://gerrit.example.com/c/All-Projects/+/8 add file [NEW]\n"

	server, repository := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "Projects")
	commitToRef(t, cl)
	writeHook(t, repository, progressHook+"cat <<'END'\n"+message+"END\n")

	output, err := cl.Push(refProject, "origin", "HEAD:refs/heads/new")
	require.NoError(t, err)
	assert.Equal(t, "\rProcessing changes: refs: 1\rProcessing changes: refs: 1, done    \n"+message, output)
}

func TestClient_ServerStopsToAnswer(t *testing.T) {
	assert.Equal(t, 5*time.Minute, New("", "", "", "").timeLimit)

	tests := []struct {
		name string
		stop func(w http.ResponseWriter, r *http.Request) bool
	}{
		{
			name: "no answer",
			stop: func(http.ResponseWriter, *http.Request) bool { return true },
		},
		{
			name: "stop in the body of the references",
			stop: func(w http.ResponseWriter, r *http.Request) bool {
				service := r.URL.Query().Get("service")
				w.Header().Set("Content-Type", "application/x-"+service+"-advertisement")

				encoder := pktline.NewEncoder(w)
				_ = encoder.EncodeString("# service=" + service + "\n")
				_ = encoder.Flush()
				_ = http.NewResponseController(w).Flush()

				return true
			},
		},
		{
			name: "stop in the body of the result",
			stop: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPost {
					return false
				}

				w.Header().Set("Content-Type", "application/x-"+path.Base(r.URL.Path)+"-result")
				_, _ = io.Copy(w, strings.NewReader("00"))
				_ = http.NewResponseController(w).Flush()

				return true
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, repository := newRefOrigin(t)
			gitOutput(t, "--git-dir", repository, "update-ref", "refs/heads/master", configRef)
			gitOutput(t, "--git-dir", repository, "symbolic-ref", "HEAD", "refs/heads/master")

			pushClient := New(server.URL+"/a", t.TempDir(), "admin", "secret")
			commitToRef(t, pushClient)

			backend := server.Config.Handler
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })

			server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !tt.stop(w, r) {
					backend.ServeHTTP(w, r)
					return
				}

				<-release
			})

			cloneClient := New(server.URL+"/a", t.TempDir(), "admin", "secret")
			refClient := New(server.URL+"/a", t.TempDir(), "admin", "secret")

			for _, cl := range []*Client{cloneClient, refClient, pushClient} {
				cl.timeLimit = time.Second
			}

			var cloneErr, refErr, pushErr error

			var operations sync.WaitGroup

			start := time.Now()

			operations.Go(func() { _, cloneErr = cloneClient.Clone(refProject) })
			operations.Go(func() { _, refErr = refClient.CloneRef(refProject, configRef) })
			operations.Go(func() { _, pushErr = pushClient.Push(refProject, "origin", "HEAD:"+configRef) })
			operations.Wait()

			assert.Less(t, time.Since(start), 30*time.Second)

			for _, err := range []error{cloneErr, refErr, pushErr} {
				require.ErrorContains(t, err, "context deadline exceeded")
			}
		})
	}
}
