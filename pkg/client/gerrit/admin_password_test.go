package gerrit

import (
	"net/http"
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

func newLoginServer(t *testing.T, loginStatus, tokenStatus int) *fakeGerrit {
	t.Helper()

	return newFakeGerrit(t, map[string]answer{loginCall: {status: loginStatus}, tokenCall: {status: tokenStatus}})
}

func TestClient_ReplacePassword(t *testing.T) {
	server := newLoginServer(t, http.StatusOK, http.StatusCreated)
	shared := resty.New()
	cl := NewClient(nil, shared)
	defaultUser := resty.DefaultClient.UserInfo

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, testStoredPassword)
	require.NoError(t, err)

	assert.Equal(t, []string{loginCall, tokenCall}, server.calls)
	assert.Equal(t, []string{"admin:initial-value", "admin:initial-value"}, server.logins)
	assert.JSONEq(t, `{"id":"default","token":"stored-value"}`, server.bodies[tokenCall])
	assert.Same(t, shared, cl.resty)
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
			server := newLoginServer(t, tt.loginStatus, tt.tokenStatus)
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
	server := newLoginServer(t, http.StatusOK, http.StatusCreated)
	cl := Client{}

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, "")
	require.ErrorContains(t, err, "is empty")

	assert.Empty(t, server.calls)
}

func TestClient_ReplacePassword_ConnectionError(t *testing.T) {
	server := newLoginServer(t, http.StatusOK, http.StatusCreated)
	server.Close()

	cl := Client{}

	err := cl.ReplacePassword(server.URL+"/a/", testAdmin, testInitialPassword, testStoredPassword)
	require.Error(t, err)

	assert.False(t, IsErrUnauthorized(err))
	assert.NotContains(t, err.Error(), testInitialPassword)
	assert.NotContains(t, err.Error(), testStoredPassword)
}
