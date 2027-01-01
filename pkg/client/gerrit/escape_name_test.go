package gerrit

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_EscapesNamesInPath(t *testing.T) {
	names := []struct {
		plain   string
		escaped string
	}{
		{plain: "team/app", escaped: "team%2Fapp"},
		{plain: "a+b c", escaped: "a%2Bb%20c"},
		{plain: "100%", escaped: "100%25"},
		{plain: "team%2Fapp", escaped: "team%252Fapp"},
	}

	requests := []struct {
		name   string
		status int
		do     func(cl *Client, name string) error
		want   []string
	}{
		{
			name:   "create project",
			status: http.StatusCreated,
			do:     func(cl *Client, name string) error { return cl.CreateProject(&Project{Name: name}) },
			want:   []string{"PUT /a/projects/{name}"},
		},
		{
			name:   "get project",
			status: http.StatusNotFound,
			do: func(cl *Client, name string) error {
				_, err := cl.GetProject(name)
				return err
			},
			want: []string{"GET /a/projects/{name}"},
		},
		{
			name:   "update project",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.UpdateProject(&Project{Name: name}) },
			want:   []string{"PUT /a/projects/{name}/description", "PUT /a/projects/{name}/parent"},
		},
		{
			name:   "delete project",
			status: http.StatusNotFound,
			do:     func(cl *Client, name string) error { return cl.DeleteProject(name) },
			want:   []string{"POST /a/projects/{name}/delete-project~delete", "GET /a/projects/{name}"},
		},
		{
			name:   "list project branches",
			status: http.StatusNotFound,
			do: func(cl *Client, name string) error {
				_, err := cl.ListProjectBranches(name)
				return err
			},
			want: []string{"GET /a/projects/{name}/branches/"},
		},
		{
			name:   "add access rights",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.AddAccessRights(name, nil) },
			want:   []string{"POST /a/projects/{name}/access"},
		},
		{
			name:   "update access rights",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.UpdateAccessRights(name, nil) },
			want:   []string{"POST /a/projects/{name}/access"},
		},
		{
			name:   "delete access rights",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.DeleteAccessRights(name, nil) },
			want:   []string{"POST /a/projects/{name}/access"},
		},
		{
			name:   "set project parent",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.SetProjectParent(name, "parent") },
			want:   []string{"PUT /a/projects/{name}/parent"},
		},
		{
			name:   "create group",
			status: http.StatusConflict,
			do: func(cl *Client, name string) error {
				_, err := cl.CreateGroup(name, "", true)
				return err
			},
			want: []string{"PUT /a/groups/{name}"},
		},
		{
			name:   "update group",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.UpdateGroup(name, "", true) },
			want:   []string{"PUT /a/groups/{name}/description", "PUT /a/groups/{name}/options"},
		},
		{
			name:   "group exists",
			status: http.StatusNotFound,
			do: func(cl *Client, name string) error {
				_, err := cl.GroupExists(name)
				return err
			},
			want: []string{"GET /a/groups/{name}"},
		},
		{
			name:   "add group member",
			status: http.StatusNotFound,
			do: func(cl *Client, name string) error {
				_, err := cl.AddUserToGroup(name, name)
				return err
			},
			want: []string{"PUT /a/groups/{name}/members/{name}"},
		},
		{
			name:   "delete group member",
			status: http.StatusNotFound,
			do:     func(cl *Client, name string) error { return cl.DeleteUserFromGroup(name, name) },
			want:   []string{"DELETE /a/groups/{name}/members/{name}", "GET /a/groups/{name}/members/"},
		},
		{
			name:   "create user",
			status: http.StatusNotFound,
			do:     func(cl *Client, name string) error { return cl.CreateUser(name, testUserPass, testFullName) },
			want:   []string{"GET /a/accounts/{name}", "PUT /a/accounts/{name}"},
		},
		{
			name:   "get change",
			status: http.StatusNotFound,
			do: func(cl *Client, name string) error {
				_, err := cl.ChangeGet(name)
				return err
			},
			want: []string{"GET /a/changes/{name}"},
		},
		{
			name:   "abandon change",
			status: http.StatusOK,
			do:     func(cl *Client, name string) error { return cl.ChangeAbandon(name) },
			want:   []string{"POST /a/changes/{name}/abandon"},
		},
	}

	for _, rq := range requests {
		for _, n := range names {
			t.Run(rq.name+" "+n.plain, func(t *testing.T) {
				want := make([]string, 0, len(rq.want))
				answers := map[string]answer{}

				for _, call := range rq.want {
					call = strings.ReplaceAll(call, "{name}", n.escaped)
					want = append(want, call)
					answers[call] = answer{status: rq.status}
				}

				server := newFakeGerrit(t, answers)

				err := rq.do(server.client(), n.plain)
				if rq.status < http.StatusBadRequest {
					require.NoError(t, err)
				}

				assert.Equal(t, want, server.calls)
			})
		}
	}
}

func TestEscapeName_Decode(t *testing.T) {
	for _, name := range []string{"team/app", "a+b c", "100%", "team%2Fapp"} {
		asForm, err := url.QueryUnescape(escapeName(name))
		require.NoError(t, err)
		assert.Equal(t, name, asForm)

		asPath, err := url.PathUnescape(escapeName(name))
		require.NoError(t, err)
		assert.Equal(t, name, asPath)
	}
}

func TestClient_CreateProject_Lists(t *testing.T) {
	const createCall = "PUT /a/projects/team%2Fapp"

	tests := []struct {
		name string
		prj  Project
		want string
	}{
		{
			name: "branch and owner",
			prj:  Project{Name: "team/app", Parent: "base", Branches: "master", Owners: "Project Bootstrappers"},
			want: `{"name":"team/app","parent":"base","permissions_only":false,"create_empty_commit":false,
				"branches":["master"],"owners":["Project Bootstrappers"]}`,
		},
		{
			name: "no branch and no owner",
			prj:  Project{Name: "team/app", CreateEmptyCommit: true},
			want: `{"name":"team/app","permissions_only":false,"create_empty_commit":true}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeGerrit(t, map[string]answer{createCall: {status: http.StatusCreated}})

			require.NoError(t, server.client().CreateProject(&tt.prj))
			assert.JSONEq(t, tt.want, server.bodies[createCall])
		})
	}
}
