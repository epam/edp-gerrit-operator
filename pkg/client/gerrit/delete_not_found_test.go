package gerrit

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	deleteProjectCall = "POST /a/projects/team%2Fapp/delete-project~delete"
	getProjectCall    = "GET /a/projects/team%2Fapp"
	deleteAccessCall  = "POST /a/projects/app/access"
	deleteMemberCall  = "DELETE /a/groups/devs/members/john"
	listMembersCall   = "GET /a/groups/devs/members/"
)

func TestClient_Delete_NotFoundIsTyped(t *testing.T) {
	t.Parallel()

	deletes := []struct {
		name string
		call string
		do   func(cl *Client) error
	}{
		{name: "project", call: deleteProjectCall, do: func(cl *Client) error { return cl.DeleteProject("team/app") }},
		{name: "access rights", call: deleteAccessCall, do: func(cl *Client) error { return cl.DeleteAccessRights("app", nil) }},
		{name: "group member", call: deleteMemberCall, do: func(cl *Client) error { return cl.DeleteUserFromGroup("devs", "john") }},
	}

	statuses := []struct {
		status       int
		wantNotFound bool
	}{
		{status: http.StatusNotFound, wantNotFound: true},
		{status: http.StatusUnauthorized},
		{status: http.StatusForbidden},
		{status: http.StatusConflict},
		{status: http.StatusInternalServerError},
		{status: http.StatusServiceUnavailable},
	}

	for _, d := range deletes {
		for _, s := range statuses {
			t.Run(d.name+" "+http.StatusText(s.status), func(t *testing.T) {
				t.Parallel()

				server := newFakeGerrit(t, map[string]answer{d.call: {status: s.status}})

				err := d.do(server.client())
				require.Error(t, err)

				assert.Equal(t, s.wantNotFound, IsErrDoesNotExist(err), "error: %v", err)
				assert.Equal(t, d.call, server.calls[0])
			})
		}
	}
}

func TestClient_Delete_NoAnswerIsNotTyped(t *testing.T) {
	t.Parallel()

	server := newFakeGerrit(t, nil)
	cl := server.client()
	server.Close()

	for _, err := range []error{
		cl.DeleteProject("app"),
		cl.DeleteAccessRights("app", nil),
		cl.DeleteUserFromGroup("devs", "john"),
	} {
		require.Error(t, err)
		assert.False(t, IsErrDoesNotExist(err), "error: %v", err)
	}
}

// Gerrit answers 404 to the delete call also when the delete-project plugin is not installed.
func TestClient_DeleteProject_NotFoundButProjectIsNotGone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		project answer
		wantErr string
	}{
		{
			name:    "project exists",
			project: answer{status: http.StatusOK, body: ")]}'\n{\"name\":\"team/app\"}"},
			wantErr: "delete-project plugin",
		},
		{
			name:    "project cannot be read",
			project: answer{status: http.StatusServiceUnavailable},
			wantErr: "503",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := newFakeGerrit(t, map[string]answer{getProjectCall: tt.project})

			err := server.client().DeleteProject("team/app")
			require.ErrorContains(t, err, tt.wantErr)

			assert.False(t, IsErrDoesNotExist(err))
			assert.Equal(t, []string{deleteProjectCall, getProjectCall}, server.calls)
		})
	}
}

func TestClient_DeleteUserFromGroup_MethodNotAllowed(t *testing.T) {
	tests := []struct {
		name         string
		members      answer
		wantNotFound bool
		wantErr      string
	}{
		{
			name:         "group is not internal",
			members:      answer{status: http.StatusMethodNotAllowed},
			wantNotFound: true,
			wantErr:      "group devs is not an internal group",
		},
		{
			name:    "proxy refuses the delete",
			members: answer{status: http.StatusOK, body: ")]}'\n[]"},
			wantErr: "wrong response code: 405",
		},
		{
			name:    "members cannot be read",
			members: answer{status: http.StatusServiceUnavailable},
			wantErr: "wrong response code: 405",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeGerrit(t, map[string]answer{
				deleteMemberCall: {status: http.StatusMethodNotAllowed},
				listMembersCall:  tt.members,
			})

			err := server.client().DeleteUserFromGroup("devs", "john")
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.wantNotFound, IsErrDoesNotExist(err), "error: %v", err)
			assert.Equal(t, []string{deleteMemberCall, listMembersCall}, server.calls)
		})
	}
}

// Gerrit answers 404 also for a member that it does not resolve, for example an inactive account.
func TestClient_DeleteUserFromGroup_NotFound(t *testing.T) {
	t.Parallel()

	const members = ")]}'\n" + `[{"_account_id":1000096,"name":"John Doe","email":"john.doe@example.com","username":"john"}]`

	tests := []struct {
		name         string
		accountID    string
		members      answer
		wantNotFound bool
		wantErr      string
	}{
		{name: "group is gone", accountID: "john", members: answer{status: http.StatusNotFound}, wantNotFound: true},
		{name: "account is not a member", accountID: "jane", members: answer{status: http.StatusOK, body: members}, wantNotFound: true},
		{name: "group is empty", accountID: "john", members: answer{status: http.StatusOK, body: ")]}'\n[]"}, wantNotFound: true},
		{name: "member by username", accountID: "john", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "member by email", accountID: "John.Doe@example.com", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "member by full name", accountID: "John Doe", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "member by name and email", accountID: "John Doe <john.doe@example.com>", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "member by name and account ID", accountID: "John Doe (1000096)", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "member by account ID", accountID: "1000096", members: answer{status: http.StatusOK, body: members}, wantErr: "1000096"},
		{name: "members cannot be read", accountID: "john", members: answer{status: http.StatusServiceUnavailable}, wantErr: "503"},
		{name: "members answer is not correct", accountID: "john", members: answer{status: http.StatusOK}, wantErr: "wrong gerrit body format"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := newFakeGerrit(t, map[string]answer{listMembersCall: tt.members})

			err := server.client().DeleteUserFromGroup("devs", tt.accountID)
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.wantNotFound, IsErrDoesNotExist(err), "error: %v", err)
		})
	}
}
