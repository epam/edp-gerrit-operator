package gerrit

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	platformMock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

const (
	uuid = "Bxfh1wAg_qyZQNdy5VKc7gNZgoLFm67YHbWhFvvk"

	testUser     = "edp-ci"
	testUserPass = "user-value"
	testFullName = "EDP CI bot"

	getUserCall      = "GET /a/accounts/edp-ci"
	createUserCall   = "PUT /a/accounts/edp-ci"
	getBootstrappers = "GET /a/groups/Project%20Bootstrappers"
	addBootstrappers = "PUT /a/groups/Project%20Bootstrappers/members/edp-ci"
	flushCall        = "POST /a/config/server/caches/"
)

type answer struct {
	status int
	body   string
}

type fakeGerrit struct {
	*httptest.Server
	calls  []string
	logins []string
	bodies map[string]string
}

// newFakeGerrit starts an HTTP server with one answer for each call. An absent call gets 404.
// An error answer has the password and the body of the request in it.
func newFakeGerrit(t *testing.T, answers map[string]answer) *fakeGerrit {
	t.Helper()

	f := &fakeGerrit{bodies: map[string]string{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.EscapedPath()
		f.calls = append(f.calls, call)

		login, userPassword, _ := r.BasicAuth()
		f.logins = append(f.logins, login+":"+userPassword)

		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		f.bodies[call] = string(body)

		if len(body) > 0 {
			assert.True(t, strings.HasPrefix(r.Header.Get(contentType), applicationJson))
		}

		a, ok := answers[call]
		if !ok {
			a = answer{status: http.StatusNotFound}
		}

		if a.status >= http.StatusBadRequest {
			a.body = userPassword + string(body)
		}

		w.WriteHeader(a.status)

		_, err = w.Write([]byte(a.body))
		assert.NoError(t, err)
	}))
	t.Cleanup(f.Close)

	return f
}

func (f *fakeGerrit) client() *Client {
	cl := NewClient(nil, resty.New().SetHostURL(f.URL+"/a/"))

	return &cl
}

func groupAnswer(id string) answer {
	return answer{status: http.StatusOK, body: ")]}'\n{\"id\":\"" + id + "\"}"}
}

func memberAnswer(status int) answer {
	return answer{status: status, body: ")]}'\n{\"_account_id\":1000096}"}
}

func TestClient_CreateUser(t *testing.T) {
	server := newFakeGerrit(t, map[string]answer{createUserCall: {status: http.StatusCreated}})

	err := server.client().CreateUser(testUser, testUserPass, testFullName)
	require.NoError(t, err)

	assert.Equal(t, []string{getUserCall, createUserCall}, server.calls)
	assert.JSONEq(t,
		`{"name":"EDP CI bot","tokens":[{"id":"default","token":"user-value"}]}`,
		server.bodies[createUserCall])
}

func TestClient_CreateUser_Exists(t *testing.T) {
	server := newFakeGerrit(t, map[string]answer{getUserCall: {status: http.StatusOK}})

	err := server.client().CreateUser(testUser, testUserPass, testFullName)
	require.NoError(t, err)

	assert.Equal(t, []string{getUserCall}, server.calls)
}

func TestClient_CreateUser_Error(t *testing.T) {
	tests := []struct {
		name      string
		password  string
		answers   map[string]answer
		wantErr   string
		wantCalls []string
	}{
		{
			name:      "account read fails",
			password:  testUserPass,
			answers:   map[string]answer{getUserCall: {status: http.StatusServiceUnavailable}},
			wantErr:   "503",
			wantCalls: []string{getUserCall},
		},
		{
			name:      "account create is refused",
			password:  testUserPass,
			answers:   map[string]answer{createUserCall: {status: http.StatusBadRequest}},
			wantErr:   "400",
			wantCalls: []string{getUserCall, createUserCall},
		},
		{
			name:      "account create has a conflict",
			password:  testUserPass,
			answers:   map[string]answer{createUserCall: {status: http.StatusConflict}},
			wantErr:   "409",
			wantCalls: []string{getUserCall, createUserCall},
		},
		{
			name:      "password is empty",
			wantErr:   "is empty",
			wantCalls: []string{getUserCall},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeGerrit(t, tt.answers)

			err := server.client().CreateUser(testUser, tt.password, testFullName)
			require.ErrorContains(t, err, tt.wantErr)

			assert.NotContains(t, err.Error(), testUserPass)
			assert.Equal(t, tt.wantCalls, server.calls)
		})
	}
}

func TestClient_CreateUser_ConnectionError(t *testing.T) {
	server := newFakeGerrit(t, nil)
	server.Close()

	err := server.client().CreateUser(testUser, testUserPass, testFullName)
	require.Error(t, err)

	assert.NotContains(t, err.Error(), testUserPass)
}

func TestClient_GroupExists(t *testing.T) {
	tests := []struct {
		name    string
		answer  answer
		want    bool
		wantErr string
	}{
		{
			name:   "group is present",
			answer: groupAnswer(uuid),
			want:   true,
		},
		{
			name:   "group is absent",
			answer: answer{status: http.StatusNotFound},
		},
		{
			name:    "login is refused",
			answer:  answer{status: http.StatusUnauthorized},
			wantErr: "401",
		},
		{
			name:    "answer is not JSON",
			answer:  answer{status: http.StatusOK, body: ")]}'\nno"},
			wantErr: "unable to decode",
		},
		{
			name:    "answer has no ID",
			answer:  answer{status: http.StatusOK, body: ")]}'\n{}"},
			wantErr: "has no ID",
		},
		{
			name:    "ID is not URL encoded",
			answer:  groupAnswer("%zz"),
			wantErr: "failed to decode the ID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeGerrit(t, map[string]answer{getBootstrappers: tt.answer})

			got, err := server.client().GroupExists(spec.GerritProjectBootstrappersGroupName)
			assert.Equal(t, []string{getBootstrappers}, server.calls)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestClient_AddUserToGroups(t *testing.T) {
	tests := []struct {
		name      string
		answers   map[string]answer
		wantErr   string
		wantCalls []string
	}{
		{
			name: "new member",
			answers: map[string]answer{
				getBootstrappers: groupAnswer(uuid),
				addBootstrappers: memberAnswer(http.StatusCreated),
			},
			wantCalls: []string{getBootstrappers, addBootstrappers},
		},
		{
			name: "member already",
			answers: map[string]answer{
				getBootstrappers: groupAnswer(uuid),
				addBootstrappers: memberAnswer(http.StatusOK),
			},
			wantCalls: []string{getBootstrappers, addBootstrappers},
		},
		{
			name:      "group is absent",
			wantCalls: []string{getBootstrappers},
		},
		{
			name:      "group read fails",
			answers:   map[string]answer{getBootstrappers: {status: http.StatusInternalServerError}},
			wantErr:   "500",
			wantCalls: []string{getBootstrappers},
		},
		{
			name: "member add fails",
			answers: map[string]answer{
				getBootstrappers: groupAnswer(uuid),
				addBootstrappers: {status: http.StatusUnprocessableEntity},
			},
			wantErr:   "422",
			wantCalls: []string{getBootstrappers, addBootstrappers},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeGerrit(t, tt.answers)

			err := server.client().AddUserToGroups(testUser, []string{spec.GerritProjectBootstrappersGroupName})
			assert.Equal(t, tt.wantCalls, server.calls)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}

func allGroups() map[string]answer {
	return map[string]answer{
		"GET /a/groups/Continuous%20Integration%20Tools": groupAnswer("ci-tools-id"),
		getBootstrappers:           groupAnswer("bootstrappers-id"),
		"GET /a/groups/Developers": groupAnswer("developers-id"),
		"GET /a/groups/ReadOnly":   groupAnswer("global%3Aread-only-id"),
	}
}

// newScriptsDir makes the files that InitAllProjects reads and returns the scripts directory.
func newScriptsDir(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "scripts")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "init-all-projects.sh"), []byte("script"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "..", "gerrit.config"), []byte("config"), 0o600))

	return dir
}

// newExecMock returns a platform mock that adds each command to the calls of the server.
func newExecMock(server *fakeGerrit) *platformMock.PlatformService {
	ps := &platformMock.PlatformService{}
	ps.On("ExecInPod", "", "pod", mock.Anything).
		Run(func(args mock.Arguments) {
			command := args.Get(2).([]string)
			server.calls = append(server.calls, "exec "+command[len(command)-1])
		}).
		Return(nil, nil, nil)

	return ps
}

func TestClient_InitAllProjects(t *testing.T) {
	answers := allGroups()
	answers[flushCall] = answer{status: http.StatusOK}
	server := newFakeGerrit(t, answers)

	err := server.client().InitAllProjects(&gerritApi.Gerrit{}, newExecMock(server), newScriptsDir(t), "pod")
	require.NoError(t, err)

	require.Len(t, server.calls, 8)
	assert.Equal(t,
		`exec sh /tmp/scripts/init-all-projects.sh "config" "ci-tools-id" "bootstrappers-id" "developers-id" "global:read-only-id"`,
		server.calls[6])
	assert.Equal(t, flushCall, server.calls[7])
	assert.JSONEq(t, `{"operation":"FLUSH_ALL"}`, server.bodies[flushCall])
}

func TestClient_InitAllProjects_Error(t *testing.T) {
	tests := []struct {
		name      string
		change    func(answers map[string]answer)
		wantErr   string
		wantCalls int
	}{
		{
			name:      "group is absent",
			change:    func(answers map[string]answer) { delete(answers, "GET /a/groups/ReadOnly") },
			wantErr:   "group ReadOnly is not in Gerrit",
			wantCalls: 4,
		},
		{
			name: "group read fails",
			change: func(answers map[string]answer) {
				answers[getBootstrappers] = answer{status: http.StatusInternalServerError}
			},
			wantErr:   "500",
			wantCalls: 2,
		},
		{
			name: "cache flush is refused",
			change: func(answers map[string]answer) {
				answers[flushCall] = answer{status: http.StatusForbidden}
			},
			wantErr:   "403",
			wantCalls: 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answers := allGroups()
			tt.change(answers)
			server := newFakeGerrit(t, answers)

			err := server.client().InitAllProjects(&gerritApi.Gerrit{}, newExecMock(server), newScriptsDir(t), "pod")
			require.ErrorContains(t, err, tt.wantErr)

			assert.Len(t, server.calls, tt.wantCalls)
		})
	}
}

func TestClient_InitAllProjects_NoGerritConfig(t *testing.T) {
	server := newFakeGerrit(t, nil)
	scriptsDir := newScriptsDir(t)
	require.NoError(t, os.Remove(filepath.Join(scriptsDir, "..", "gerrit.config")))

	err := server.client().InitAllProjects(&gerritApi.Gerrit{}, newExecMock(server), scriptsDir, "pod")
	require.ErrorIs(t, err, os.ErrNotExist)

	assert.ErrorContains(t, err, "Failed to read gerrit.config")
	assert.NotContains(t, err.Error(), "init-all-projects.sh")
	assert.Empty(t, server.calls)
}

// A Gerrit that does not answer must not block a reconcile worker.
func TestClient_Timeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	cl := &Client{}
	require.NoError(t, cl.InitNewRestClient(&gerritApi.Gerrit{}, server.URL+"/a/", testUser, testUserPass))
	require.Equal(t, time.Minute, cl.resty.GetClient().Timeout)

	cl.resty.SetTimeout(50 * time.Millisecond)

	_, err := cl.CheckCredentials()

	var timeoutErr net.Error
	require.ErrorAs(t, err, &timeoutErr)
	assert.True(t, timeoutErr.Timeout())
	assert.NotContains(t, err.Error(), testUserPass)
}

func TestClient_ConnectionError(t *testing.T) {
	server := newFakeGerrit(t, map[string]answer{})
	cl := server.client()
	server.Close()

	_, err := cl.GroupExists(spec.GerritReadOnlyGroupName)
	require.ErrorContains(t, err, "failed to get Gerrit group ReadOnly")

	err = checkCreated(nil, assert.AnError)
	require.ErrorIs(t, err, assert.AnError)
}
