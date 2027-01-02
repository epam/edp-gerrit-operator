package git

import (
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Clone_Failure(t *testing.T) {
	cl := New("gerrit base url", t.TempDir(), "admin", "admin")
	_, err := cl.Clone("random")
	assert.Error(t, err)
}

func TestClient_SetProjectUser(t *testing.T) {
	tmpDir := createFakeProject("test-user-repo", t)

	cl := New("base", tmpDir, "admin", "admin")
	err := cl.SetProjectUser("test-user-repo", &User{Name: "foo", Email: "bar"})
	assert.NoError(t, err)
}

func TestClient_SetProjectUserFailure(t *testing.T) {
	tmpDir := createFakeProject("test-user-repo", t)

	cl := New("base", tmpDir, "admin", "admin")
	err := cl.SetProjectUser("test-user-repo1", &User{Name: "foo", Email: "bar"})
	assert.Error(t, err)
	assert.EqualError(t, err, "unable to open repository: repository does not exist")
}

func createFakeProject(name string, t *testing.T) string {
	tmpDir := t.TempDir()
	cloneRepo := path.Join(tmpDir, name)
	repo, err := git.PlainInit(cloneRepo, false)
	assert.NoError(t, err)

	repoConf, err := repo.Config()
	assert.NoError(t, err)

	repoConf.User = struct {
		Name  string
		Email string
	}{Name: "John Doe", Email: "john@doe.org"}
	err = repo.SetConfig(repoConf)

	assert.NoError(t, err)

	fp, err := os.Create(path.Join(cloneRepo, "test.txt"))
	assert.NoError(t, err)

	_, err = fp.WriteString("test")
	assert.NoError(t, err)

	err = fp.Close()
	assert.NoError(t, err)

	cmd := exec.Command("git", "add", "test.txt")
	cmd.Dir = cloneRepo

	err = cmd.Run()
	assert.NoError(t, err)

	cmd = exec.Command("git", "commit", "-m", "init commit")
	cmd.Dir = cloneRepo

	bts, err := cmd.CombinedOutput()
	assert.NoError(t, err, string(bts))

	return tmpDir
}

func TestClient_Clone(t *testing.T) {
	tmpDir := createFakeProject("test-clone", t)

	cl := New(tmpDir, t.TempDir(), "admin", "admin")

	_, err := cl.Clone("test-clone")
	assert.NoError(t, err)
}

// newGitServer serves the repositories of root under /a/. Like Gerrit, it answers 400 to a path with an empty segment.
func newGitServer(t *testing.T, root string) *httptest.Server {
	t.Helper()

	execPath, err := exec.Command("git", "--exec-path").Output()
	require.NoError(t, err)

	backend := &cgi.Handler{
		Path: path.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Root: "/a",
		// git-http-backend accepts a push only from a user that the web server authenticated.
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=admin"},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "//") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	return server
}

func TestClient_CloneAndPush_BaseURL(t *testing.T) {
	// Without this, git push gives the test password to the credential helper of the developer.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("no_proxy", "127.0.0.1")

	tests := []struct {
		name    string
		urlPath string
	}{
		{name: "no final slash", urlPath: "/a"},
		{name: "one final slash", urlPath: "/a/"},
		{name: "two final slashes", urlPath: "/a//"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := &User{Name: "John Doe", Email: "john@example.com"}
			root := t.TempDir()

			served, err := git.PlainInit(path.Join(root, "demo"), false)
			require.NoError(t, err)

			servedTree, err := served.Worktree()
			require.NoError(t, err)

			_, err = servedTree.Commit("init commit", &git.CommitOptions{
				AllowEmptyCommits: true,
				Author:            &object.Signature{Name: user.Name, Email: user.Email},
			})
			require.NoError(t, err)

			server := newGitServer(t, root)
			cl := New(server.URL+tt.urlPath, t.TempDir(), "admin", "secret")

			clonePath, err := cl.Clone("demo")
			require.NoError(t, err)

			cloned, err := git.PlainOpen(clonePath)
			require.NoError(t, err)

			origin, err := cloned.Remote("origin")
			require.NoError(t, err)
			assert.Equal(t, []string{server.URL + "/a/demo"}, origin.Config().URLs)

			require.NoError(t, cl.SetFileContents("demo", "new.txt", "new"))
			require.NoError(t, cl.Commit("demo", "add file", []string{"new.txt"}, user))

			_, err = cl.Push("demo", "origin", "HEAD:refs/for/master")
			require.NoError(t, err)

			head, err := cloned.Head()
			require.NoError(t, err)

			pushed, err := served.Reference("refs/for/master", false)
			require.NoError(t, err)
			assert.Equal(t, head.Hash(), pushed.Hash())
		})
	}
}

func TestClient_Merge(t *testing.T) {
	projectName := "test-merge"

	tmpDir := createFakeProject(projectName, t)

	cmd := exec.Command("git", "branch", "demo")
	cmd.Dir = path.Join(tmpDir, projectName)
	err := cmd.Run()
	assert.NoError(t, err)

	cl := New(tmpDir, tmpDir, "admin", "admin")
	err = cl.Merge(projectName, "demo", "master")
	assert.ErrorIs(t, err, ErrNothingToCommit)

	require.NoError(t, cl.SetFileContents(projectName, "new.txt", "new"))
	require.NoError(t, cl.Commit(projectName, "add file", []string{"new.txt"}, &User{Name: "John Doe", Email: "john@example.com"}))
	require.NoError(t, cl.Merge(projectName, "master", "demo"))
}

func TestClient_Merge_Failure(t *testing.T) {
	cl := New(t.TempDir(), t.TempDir(), "admin", "admin")
	err := cl.Merge("test", "demo", "master")
	assert.Error(t, err)
}

func TestClient_GerritBaseURL(t *testing.T) {
	cl := New("test", "", "", "")
	if cl.GerritBaseURL() != "test" {
		t.Fatal("wrong gerrit base url")
	}
}

func TestClient_GenerateChangeID(t *testing.T) {
	cl := Client{}

	first, err := cl.GenerateChangeID()
	require.NoError(t, err)
	assert.Regexp(t, "^I[0-9a-f]{40}$", first)

	second, err := cl.GenerateChangeID()
	require.NoError(t, err)
	assert.NotEqual(t, first, second)
}

func TestClient_SetFileContents(t *testing.T) {
	tmpDir := createFakeProject("demo", t)

	cl := New(tmpDir, tmpDir, "admin", "admin")
	err := cl.SetFileContents("demo", "test.txt", "test")
	assert.NoError(t, err)

	err = cl.SetFileContents("demo-fail", "test.txt", "test")
	assert.Error(t, err)
}

func TestClient_Commit(t *testing.T) {
	tmpDir := createFakeProject("demo", t)

	cl := New(tmpDir, tmpDir, "admin", "admin")
	err := cl.SetFileContents("demo", "kwest.txt", "kwest")
	assert.NoError(t, err)

	err = cl.Commit("demo", "test commit", []string{"kwest.txt"},
		&User{Name: "mike", Email: "mk@gmail.com"})
	assert.NoError(t, err)

	err = cl.Commit("demo-failure", "fail", []string{}, nil)
	assert.Error(t, err)
	assert.EqualError(t, err, "unable to open repository: repository does not exist")

	err = cl.Commit("demo", "test commit", []string{"11kwest.txt"},
		&User{Name: "mike", Email: "mk@gmail.com"})
	assert.EqualError(t, err, "unable to add file: 11kwest.txt: entry not found")
}

func TestClient_CheckoutBranch(t *testing.T) {
	tmpDir := createFakeProject("demo", t)

	cmd := exec.Command("git", "branch", "test-checkout")
	cmd.Dir = path.Join(tmpDir, "demo")
	err := cmd.Run()
	assert.NoError(t, err)

	cl := New(tmpDir, tmpDir, "admin", "admin")
	err = cl.CheckoutBranch("demo", "test-checkout")
	assert.NoError(t, err)

	err = cl.CheckoutBranch("demo", "test-checkout-2")
	assert.ErrorIs(t, err, ErrRefused)
	assert.EqualError(t, err, `targetBranch is refused: "test-checkout-2": it is not the default branch of the project`)

	err = cl.CheckoutBranch("demo-failure", "test-checkout")
	assert.EqualError(t, err, "unable to open repository: repository does not exist")
}

func TestClient_Push(t *testing.T) {
	tmpDir := createFakeProject("demo", t)

	cl := New(tmpDir, tmpDir, "admin", "admin")
	_, err := cl.Push("demo", "origin", "HEAD:refs/for/master")
	assert.EqualError(t, err, "unable to create new remote: unable to get origin remote: remote not found")
}

func TestClient_RemoveFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	projectDir := path.Join(tmp, "test")
	require.NoError(t, os.MkdirAll(projectDir, 0o777))

	tests := []struct {
		name     string
		filePath string
		prepare  func(t *testing.T)
		want     bool
		wantErr  require.ErrorAssertionFunc
	}{
		{
			name:     "file exists",
			filePath: "test.txt",
			prepare: func(t *testing.T) {
				_, err := os.Create(path.Join(projectDir, "test.txt"))
				require.NoError(t, err)
			},
			want:    true,
			wantErr: require.NoError,
		},
		{
			name:     "file does not exist",
			filePath: "test.txt",
			prepare: func(t *testing.T) {
			},
			want:    false,
			wantErr: require.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.prepare(t)

			c := &Client{
				workingDir: tmp,
			}

			got, err := c.RemoveFile("test", tt.filePath)
			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// newProjectDir returns the working directory of the project "demo".
func newProjectDir(t *testing.T) string {
	t.Helper()

	workingDir := t.TempDir()
	projectDir := path.Join(workingDir, "demo")

	repo, err := git.PlainInit(projectDir, false)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(path.Join(workingDir, "outside.txt"), []byte("outside"), 0o600))
	require.NoError(t, os.Mkdir(path.Join(projectDir, "dir"), 0o755))
	require.NoError(t, os.Mkdir(path.Join(projectDir, "submodule"), 0o755))
	require.NoError(t, os.WriteFile(path.Join(projectDir, "dir/file.txt"), []byte("old"), 0o600))
	require.NoError(t, os.Symlink("dir", path.Join(projectDir, "dir-link")))
	require.NoError(t, os.Symlink("dir/file.txt", path.Join(projectDir, "file-link")))
	require.NoError(t, os.Symlink("..", path.Join(projectDir, "outside-link")))

	idx, err := repo.Storer.Index()
	require.NoError(t, err)

	idx.Add("submodule").Mode = filemode.Submodule
	require.NoError(t, repo.Storer.SetIndex(idx))

	return workingDir
}

func TestClient_CheckFilePath(t *testing.T) {
	workingDir := newProjectDir(t)
	cl := New("", workingDir, "", "")

	const set, remove = false, true

	tests := []struct {
		filePath string
		remove   bool
		want     string
		refused  bool
	}{
		{filePath: "dir/file.txt", remove: set, want: "dir/file.txt"},
		{filePath: "dir/file.txt", remove: remove, want: "dir/file.txt"},
		{filePath: "//dir/file.txt", remove: set, want: "dir/file.txt"},
		{filePath: "dir/../dir/./file.txt", remove: set, want: "dir/file.txt"},
		{filePath: "new/nested/file.txt", remove: set, want: "new/nested/file.txt"},
		{filePath: ".gitignore", remove: set, want: ".gitignore"},
		{filePath: "file-link", remove: remove, want: "file-link"},
		{filePath: "submodule", remove: remove, want: "submodule"},
		{filePath: "submodule-docs/file.txt", remove: set, want: "submodule-docs/file.txt"},

		{filePath: "", remove: set, refused: true},
		{filePath: "/", remove: remove, refused: true},
		{filePath: "dir/..", remove: remove, refused: true},
		{filePath: "../outside.txt", remove: set, refused: true},
		{filePath: "../outside.txt", remove: remove, refused: true},
		{filePath: "/../outside.txt", remove: set, refused: true},
		{filePath: "dir/../../outside.txt", remove: set, refused: true},
		{filePath: "outside-link/outside.txt", remove: set, refused: true},
		{filePath: "outside-link/outside.txt", remove: remove, refused: true},
		{filePath: "dir-link/file.txt", remove: set, refused: true},
		{filePath: "file-link", remove: set, refused: true},
		{filePath: ".git/config", remove: remove, refused: true},
		{filePath: "dir/.GIT", remove: set, refused: true},
		{filePath: "dir", remove: set, refused: true},
		{filePath: "dir", remove: remove, refused: true},
		{filePath: "submodule", remove: set, refused: true},
		{filePath: "submodule/file.txt", remove: set, refused: true},
		{filePath: "dir/../submodule/dir/file.txt", remove: remove, refused: true},
		{filePath: "dir/file.txt/new.txt", remove: set, refused: true},
		{filePath: "dir/file.txt/new.txt", remove: remove, refused: true},
		{filePath: "docs/aux.go", remove: set, refused: true},
		{filePath: "docs/new\nline.txt", remove: set, refused: true},
		{filePath: strings.Repeat("n", 300), remove: set, refused: true},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q remove=%t", tt.filePath, tt.remove), func(t *testing.T) {
			got, err := cl.CheckFilePath("demo", tt.filePath, tt.remove)
			assert.Equal(t, tt.want, got)

			if tt.refused {
				require.ErrorIs(t, err, ErrRefused)
				assert.ErrorContains(t, err, fmt.Sprintf("%q", tt.filePath))

				return
			}

			require.NoError(t, err)
		})
	}

	_, err := cl.CheckFilePath("absent", "file.txt", set)
	require.EqualError(t, err, "unable to open repository: repository does not exist")
}

func TestClient_FileChangesStayInProject(t *testing.T) {
	workingDir := newProjectDir(t)
	cl := New("", workingDir, "", "")

	for _, filePath := range []string{"../outside.txt", "/../outside.txt", "outside-link/outside.txt"} {
		t.Run(filePath, func(t *testing.T) {
			require.Error(t, cl.SetFileContents("demo", filePath, "new"))

			removed, err := cl.RemoveFile("demo", filePath)
			require.Error(t, err)
			assert.False(t, removed)

			content, err := os.ReadFile(path.Join(workingDir, "outside.txt"))
			require.NoError(t, err)
			assert.Equal(t, "outside", string(content))
		})
	}

	require.Error(t, cl.SetFileContents("demo", "outside-link/new/file.txt", "new"))
	assert.NoDirExists(t, path.Join(workingDir, "new"))
}
