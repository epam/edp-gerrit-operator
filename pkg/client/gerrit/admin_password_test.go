package gerrit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"
)

const (
	testAdmin           = "admin"
	testInitialPassword = "initial-value"
	testStoredPassword  = "stored-value"

	loginCall = "GET /a/config/server/summary"
	tokenCall = "PUT /a/accounts/self/tokens/default"
)

type gerritServer struct {
	*httptest.Server
	calls     []string
	tokenBody string
}

// newGerritServer starts an HTTP server that answers the login call and the token call with the given codes.
// It returns the request credentials and the request body in each error answer.
func newGerritServer(t *testing.T, loginStatus, tokenStatus int) *gerritServer {
	t.Helper()

	s := &gerritServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.Path
		s.calls = append(s.calls, call)

		username, userPassword, _ := r.BasicAuth()
		assert.Equal(t, testAdmin, username)
		assert.Equal(t, testInitialPassword, userPassword)

		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		status := loginStatus
		if call == tokenCall {
			status = tokenStatus
			s.tokenBody = string(body)

			assert.Equal(t, applicationJson, r.Header.Get(contentType))
		}

		w.WriteHeader(status)

		_, err = w.Write([]byte(userPassword + string(body)))
		assert.NoError(t, err)
	}))
	t.Cleanup(s.Close)

	return s
}

func TestClient_ReplacePassword(t *testing.T) {
	server := newGerritServer(t, http.StatusOK, http.StatusCreated)
	shared := resty.New()
	cl := NewClient(nil, shared, nil)
	defaultUser := resty.DefaultClient.UserInfo

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, testStoredPassword)
	require.NoError(t, err)

	assert.Equal(t, []string{loginCall, tokenCall}, server.calls)
	assert.JSONEq(t, `{"id":"default","token":"stored-value"}`, server.tokenBody)
	assert.Same(t, shared, cl.Resty())
	assert.Nil(t, shared.UserInfo)
	assert.Equal(t, defaultUser, resty.DefaultClient.UserInfo)
}

func TestClient_ReplacePassword_Error(t *testing.T) {
	tests := []struct {
		name             string
		loginStatus      int
		tokenStatus      int
		wantErr          string
		wantUnauthorized bool
		wantCalls        []string
	}{
		{
			name:             "login is refused",
			loginStatus:      http.StatusUnauthorized,
			wantErr:          "401",
			wantUnauthorized: true,
			wantCalls:        []string{loginCall},
		},
		{
			name:        "login fails",
			loginStatus: http.StatusServiceUnavailable,
			wantErr:     "503",
			wantCalls:   []string{loginCall},
		},
		{
			name:        "token is refused",
			loginStatus: http.StatusOK,
			tokenStatus: http.StatusBadRequest,
			wantErr:     "400",
			wantCalls:   []string{loginCall, tokenCall},
		},
		{
			name:        "token call is not authorized",
			loginStatus: http.StatusOK,
			tokenStatus: http.StatusUnauthorized,
			wantErr:     "401",
			wantCalls:   []string{loginCall, tokenCall},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newGerritServer(t, tt.loginStatus, tt.tokenStatus)
			cl := Client{}

			err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, testStoredPassword)
			require.Error(t, err)

			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Equal(t, tt.wantUnauthorized, IsErrUnauthorized(err))
			assert.Equal(t, tt.wantCalls, server.calls)
			assert.NotContains(t, err.Error(), testInitialPassword)
			assert.NotContains(t, err.Error(), testStoredPassword)
		})
	}
}

func TestClient_ReplacePassword_EmptyPassword(t *testing.T) {
	server := newGerritServer(t, http.StatusOK, http.StatusCreated)
	cl := Client{}

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, "")
	require.ErrorContains(t, err, "is empty")

	assert.Empty(t, server.calls)
}

func TestClient_ReplacePassword_ConnectionError(t *testing.T) {
	server := newGerritServer(t, http.StatusOK, http.StatusCreated)
	server.Close()

	cl := Client{}

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, testStoredPassword)
	require.Error(t, err)

	assert.False(t, IsErrUnauthorized(err))
	assert.NotContains(t, err.Error(), testInitialPassword)
	assert.NotContains(t, err.Error(), testStoredPassword)
}
