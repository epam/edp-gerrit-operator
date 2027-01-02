package gerrit

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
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

		_, err = io.Copy(w, strings.NewReader(a.body))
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
