package mergerequest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
)

const (
	gerritRestURL   = "http://gerrit:8080/a/"
	mergeChangeID   = "Ic0ffee0000000000000000000000000000000000"
	generatedChange = "\n\nChange-Id: I[0-9a-f]{40}$"
)

type mergeInput struct {
	Project string `json:"project"`
	Branch  string `json:"branch"`
	Subject string `json:"subject"`
	Merge   struct {
		Source   string `json:"source"`
		Strategy string `json:"strategy"`
	} `json:"merge"`
	Author struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"author"`
}

type gerritServer struct {
	*gerritClient.Client
	merges       []mergeInput
	beforeMerge  func()
	noFetchURL   bool
	changeStatus string

	refusalStatus int
	refusal       string
}

func newGerritServer() *gerritServer {
	s := &gerritServer{changeStatus: StatusNew}

	transport := httpmock.NewMockTransport()
	transport.RegisterResponder(http.MethodPost, gerritRestURL+"changes/", s.createChange)
	transport.RegisterRegexpResponder(http.MethodGet, regexp.MustCompile("/a/changes/I[0-9a-f]{40}$"), s.getChange)

	cl := gerritClient.NewClient(nil, resty.New().SetTransport(transport).SetHostURL(gerritRestURL))
	s.Client = &cl

	return s
}

func (s *gerritServer) createChange(r *http.Request) (*http.Response, error) {
	if s.beforeMerge != nil {
		s.beforeMerge()
	}

	var input mergeInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		return nil, err
	}

	s.merges = append(s.merges, input)

	if s.refusalStatus != 0 {
		return httpmock.NewStringResponse(s.refusalStatus, s.refusal), nil
	}

	fetch := fmt.Sprintf(`"http": {"url": "https://admin@gerrit.example.com/a/%s"}`, input.Project)
	if s.noFetchURL {
		fetch = ""
	}

	return httpmock.NewStringResponse(http.StatusCreated, fmt.Sprintf(`)]}'
{"project": %q, "change_id": %q, "status": %q, "_number": 27, "current_revision": "c0ffee",
"revisions": {"c0ffee": {"fetch": {%s}}}}`, input.Project, mergeChangeID, s.changeStatus, fetch)), nil
}

func (s *gerritServer) getChange(r *http.Request) (*http.Response, error) {
	if len(s.merges) > 0 && path.Base(r.URL.Path) != mergeChangeID {
		return httpmock.NewStringResponse(http.StatusNotFound, "Not found"), nil
	}

	return httpmock.NewStringResponse(http.StatusOK, fmt.Sprintf(")]}'\n{\"status\": %q}", s.changeStatus)), nil
}

func TestReconcile_Merge(t *testing.T) {
	tests := []struct {
		name       string
		project    string
		noFetchURL bool
		wantURL    string
	}{
		{name: "project", project: "demo", wantURL: "https://gerrit.example.com/c/demo/+/27"},
		{name: "project in a folder", project: "team/app", wantURL: "https://gerrit.example.com/c/team/app/+/27"},
		{name: "no fetch URL in the answer", project: "demo", noFetchURL: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newGerritServer()
			server.noFetchURL = tt.noFetchURL

			mergeRequest := newMergeRequest()
			mergeRequest.Spec.ProjectName = tt.project
			mergeRequest.Spec.CommitMessage = "Add the feature\n\nSee the docs."

			f := newRequestFixture(t, mergeRequest, interceptor.Funcs{}, newGerrit(testGerrit))
			f.service.On("GetRestClient", gerritNamed(testGerrit)).Return(server, nil).Once()

			assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
			require.NoError(t, f.logger.LastError())
			f.service.AssertNotCalled(t, "GetGitClient", mock.Anything, mock.Anything)

			status := f.stored(t).Status
			assert.Equal(t, StatusNew, status.Value)
			assert.Equal(t, mergeChangeID, status.ChangeID)
			assert.Equal(t, tt.wantURL, status.ChangeURL)

			require.Len(t, server.merges, 1)

			merge := server.merges[0]
			assert.Equal(t, tt.project, merge.Project)
			assert.Equal(t, "master", merge.Branch)
			assert.Regexp(t, "^Add the feature\n\nSee the docs."+generatedChange, merge.Subject)
			assert.Equal(t, "refs/heads/feature", merge.Merge.Source)
			assert.Equal(t, "recursive", merge.Merge.Strategy)
			assert.Equal(t, "John Doe", merge.Author.Name)
			assert.Equal(t, "john@example.com", merge.Author.Email)
		})
	}
}

func TestReconcile_MergeIsRefusedByGerrit(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		answer      string
		want        []string
		wantRequeue time.Duration
	}{
		{
			name:        "nothing to merge",
			status:      http.StatusConflict,
			answer:      "'3908f58c3d66a9868aba544d8a1c984e8075ae34' has already been merged",
			want:        []string{`source branch "feature" has nothing to merge into target branch "master"`},
			wantRequeue: helper.MaxTimeOut,
		},
		{
			name:        "conflict",
			status:      http.StatusConflict,
			answer:      "merge conflict(s):\n* common.txt\n* dir/other.txt",
			want:        []string{"merge conflict(s)", "common.txt", "dir/other.txt"},
			wantRequeue: defaultRequeue,
		},
		{
			name:        "no source branch",
			status:      http.StatusBadRequest,
			answer:      "Cannot resolve 'refs/heads/feature' to a commit",
			want:        []string{"Cannot resolve 'refs/heads/feature' to a commit"},
			wantRequeue: defaultRequeue,
		},
		{
			name:        "no project",
			status:      http.StatusUnprocessableEntity,
			want:        []string{`Gerrit does not find the project "demo"`},
			wantRequeue: defaultRequeue,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newGerritServer()
			server.refusalStatus, server.refusal = tt.status, tt.answer

			f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{}, newGerrit(testGerrit))
			f.useGerritClient(server)

			assert.Equal(t, tt.wantRequeue, f.reconcile(t).RequeueAfter)

			status := f.stored(t).Status
			assert.Empty(t, status.ChangeID)
			assert.Empty(t, status.ChangeURL)

			for _, want := range tt.want {
				assert.Contains(t, status.Value, want)
			}

			server.refusalStatus = 0

			f.reconcile(t)
			assert.Equal(t, StatusNew, f.stored(t).Status.Value)
		})
	}
}
