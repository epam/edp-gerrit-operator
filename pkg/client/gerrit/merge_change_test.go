package gerrit

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"

	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
)

const createChangeURL = "http://gerrit.example.com:8080/a/changes/"

func newMergeChange() MergeChange {
	return MergeChange{
		Project:      "team/app",
		SourceBranch: "feature",
		TargetBranch: "master",
		Message:      "merge feature to master\n\nChange-Id: I123",
		AuthorName:   "John Doe",
		AuthorEmail:  "john@example.com",
	}
}

func createMergeChange(t *testing.T, status int, answer string) (*Change, string, error) {
	t.Helper()

	var body string

	transport := httpmock.NewMockTransport()
	transport.RegisterResponder(http.MethodPost, createChangeURL, func(r *http.Request) (*http.Response, error) {
		assert.True(t, strings.HasPrefix(r.Header.Get(contentType), applicationJson))

		content, err := io.ReadAll(r.Body)
		body = string(content)

		return httpmock.NewStringResponse(status, answer), err
	})

	cl := NewClient(nil, resty.New().SetTransport(transport).
		SetHostURL("http://gerrit.example.com:8080/a/").SetBasicAuth("admin", "secret").SetDisableWarn(true))

	change, err := cl.CreateMergeChange(newMergeChange())

	assert.Equal(t, 1, transport.GetTotalCallCount())

	return change, body, err
}

func TestClient_CreateMergeChange(t *testing.T) {
	change, body, err := createMergeChange(t, http.StatusCreated, `)]}'
{"id":"team%2Fapp~27","project":"team/app","change_id":"I123","status":"NEW","_number":27,"current_revision":"c0ffee",
"revisions":{"c0ffee":{"fetch":{"http":{"url":"https://admin@gerrit.example.com/a/team/app","ref":"refs/changes/27/27/1"}}}}}`)
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"project": "team/app",
		"branch": "master",
		"subject": "merge feature to master\n\nChange-Id: I123",
		"merge": {"source": "refs/heads/feature", "strategy": "recursive"},
		"author": {"name": "John Doe", "email": "john@example.com"},
		"response_format_options": ["CURRENT_REVISION"]
	}`, body)

	assert.Equal(t, "I123", change.ChangeID)
	assert.Equal(t, "NEW", change.Status)
	assert.Equal(t, "https://gerrit.example.com/c/team/app/+/27", change.URL())
}

func TestClient_CreateMergeChange_Error(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		answer      string
		want        []string
		wantNothing bool
	}{
		{
			name:        "nothing to merge",
			status:      http.StatusConflict,
			answer:      "'3908f58c3d66a9868aba544d8a1c984e8075ae34' has already been merged\n",
			wantNothing: true,
		},
		{
			name:   "conflict",
			status: http.StatusConflict,
			answer: "merge conflict(s):\n* common.txt\n* dir/other.txt",
			want:   []string{"merge conflict(s)", "common.txt", "dir/other.txt"},
		},
		{
			name:   "conflict in a file with the text of another answer",
			status: http.StatusConflict,
			answer: "merge conflict(s):\n* 'a' has already been merged",
			want:   []string{"merge conflict(s)"},
		},
		{
			name:   "no source branch",
			status: http.StatusBadRequest,
			answer: "Cannot resolve 'refs/heads/feature' to a commit",
			want:   []string{"Cannot resolve 'refs/heads/feature' to a commit"},
		},
		{
			name:   "no target branch",
			status: http.StatusBadRequest,
			answer: "Destination branch does not exist refs/heads/master",
			want:   []string{"Destination branch does not exist refs/heads/master"},
		},
		{
			name:   "no project",
			status: http.StatusUnprocessableEntity,
			want:   []string{`Gerrit does not find the project "team/app"`},
		},
		{
			name:   "not processed for another cause",
			status: http.StatusUnprocessableEntity,
			answer: "the text of Gerrit",
			want:   []string{"422", "the text of Gerrit"},
		},
		{
			name:   "no text",
			status: http.StatusServiceUnavailable,
			want:   []string{"503"},
		},
		{
			name:   "answer is not JSON",
			status: http.StatusOK,
			answer: "<html>Sign in</html>",
			want:   []string{"unable to decode"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			change, _, err := createMergeChange(t, tt.status, tt.answer)
			require.Error(t, err)
			assert.Nil(t, change)
			assert.Equal(t, tt.wantNothing, errors.Is(err, git.ErrNothingToCommit))
			assert.NotContains(t, err.Error(), "secret")

			for _, want := range tt.want {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

func TestClient_CreateMergeChange_NoAnswer(t *testing.T) {
	for _, address := range []string{createChangeURL, "http://["} {
		t.Run(address, func(t *testing.T) {
			cl := NewClient(nil, resty.New().SetTransport(httpmock.NewMockTransport()).SetHostURL(address))

			_, err := cl.CreateMergeChange(newMergeChange())
			require.ErrorContains(t, err, "unable to send the merge to Gerrit")
		})
	}
}

func TestChange_URL(t *testing.T) {
	tests := []struct {
		name    string
		project string
		fetch   string
		want    string
	}{
		{name: "project", project: "demo", fetch: "https://admin@gerrit.example.com/a/demo", want: "https://gerrit.example.com/c/demo/+/27"},
		{name: "project in a folder", project: "team/app", fetch: "https://admin@gerrit.example.com/a/team/app", want: "https://gerrit.example.com/c/team/app/+/27"},
		{name: "encoded slash", project: "team/app", fetch: "https://admin@gerrit.example.com/a/team%2Fapp", want: "https://gerrit.example.com/c/team/app/+/27"},
		{name: "space", project: "team app", fetch: "https://admin@gerrit.example.com/a/team app", want: "https://gerrit.example.com/c/team%20app/+/27"},
		{name: "port, base path and password", project: "a/demo", fetch: "http://admin:secret@gerrit.example.com:8080/review/a/a/demo", want: "http://gerrit.example.com:8080/review/c/a/demo/+/27"},
		{name: "other project", project: "demo", fetch: "https://admin@gerrit.example.com/a/other"},
		{name: "no host", project: "demo", fetch: "/a/demo"},
		{name: "not a URL", project: "demo", fetch: "https://admin:secret@gerrit.example.com:port/a/demo"},
		{name: "no fetch URL", project: "demo"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			change := Change{Project: tt.project, Number: 27, CurrentRevision: "c0ffee", Revisions: map[string]Revision{
				"c0ffee": {Fetch: map[string]FetchInfo{"http": {URL: tt.fetch}}},
			}}

			assert.Equal(t, tt.want, change.URL())
		})
	}

	assert.Empty(t, (&Change{Project: "demo", Number: 27}).URL(), "the answer has no revision")
}
