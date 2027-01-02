package gerrit

import (
	"fmt"
	"net/http"
	neturl "net/url"
	"regexp"
	"strings"

	"github.com/pkg/errors"

	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
)

// The default strategy of Gerrit refuses edits in different lines of a file if the project has mergeContent off.
const mergeStrategy = "recursive"

var alreadyMerged = regexp.MustCompile(`^'.*' has already been merged$`)

type Change struct {
	ID              string              `json:"id"`
	Project         string              `json:"project"`
	ChangeID        string              `json:"change_id"`
	Status          string              `json:"status"`
	Number          int                 `json:"_number"`
	CurrentRevision string              `json:"current_revision"`
	Revisions       map[string]Revision `json:"revisions"`
}

type Revision struct {
	Fetch map[string]FetchInfo `json:"fetch"`
}

type FetchInfo struct {
	URL string `json:"url"`
}

func (c *Change) URL() string {
	fetchURL, err := neturl.Parse(c.Revisions[c.CurrentRevision].Fetch["http"].URL)
	if err != nil || fetchURL.Host == "" {
		return ""
	}

	basePath, ok := strings.CutSuffix(fetchURL.Path, "/a/"+c.Project)
	if !ok {
		return ""
	}

	changeURL := neturl.URL{
		Scheme: fetchURL.Scheme,
		Host:   fetchURL.Host,
		Path:   fmt.Sprintf("%s/c/%s/+/%d", basePath, c.Project, c.Number),
	}

	return changeURL.String()
}

type MergeChange struct {
	Project      string
	SourceBranch string
	TargetBranch string
	Message      string
	AuthorName   string
	AuthorEmail  string
}

type changeInput struct {
	Project               string       `json:"project"`
	Branch                string       `json:"branch"`
	Subject               string       `json:"subject"`
	Merge                 mergeInput   `json:"merge"`
	Author                accountInput `json:"author"`
	ResponseFormatOptions []string     `json:"response_format_options"`
}

type mergeInput struct {
	Source   string `json:"source"`
	Strategy string `json:"strategy"`
}

type accountInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (gc *Client) CreateMergeChange(merge MergeChange) (*Change, error) {
	rsp, err := gc.resty.R().
		SetHeader(contentType, applicationJson).
		SetBody(changeInput{
			Project:               merge.Project,
			Branch:                merge.TargetBranch,
			Subject:               merge.Message,
			Merge:                 mergeInput{Source: "refs/heads/" + merge.SourceBranch, Strategy: mergeStrategy},
			Author:                accountInput{Name: merge.AuthorName, Email: merge.AuthorEmail},
			ResponseFormatOptions: []string{"CURRENT_REVISION"},
		}).
		Post("changes/")
	if err != nil {
		return nil, errors.Wrap(err, "unable to send the merge to Gerrit")
	}

	if rsp.StatusCode() == http.StatusConflict && alreadyMerged.MatchString(rsp.String()) {
		return nil, git.ErrNothingToCommit
	}

	if rsp.StatusCode() == http.StatusUnprocessableEntity && rsp.String() == "" {
		return nil, errors.Errorf("Gerrit does not find the project %q", merge.Project)
	}

	if err := parseRestyResponse(rsp, nil); err != nil {
		return nil, err
	}

	var change Change
	if err := decodeGerritResponse(rsp.String(), &change); err != nil {
		return nil, errors.Wrap(err, "unable to decode change from body")
	}

	return &change, nil
}

func (gc *Client) ChangeAbandon(changeID string) error {
	rsp, err := gc.resty.R().Post(fmt.Sprintf("changes/%s/abandon", escapeName(changeID)))
	if err = parseRestyResponse(rsp, err); err != nil {
		return errors.Wrap(err, "unable to abandon change")
	}

	return nil
}

func (gc *Client) ChangeGet(changeID string) (*Change, error) {
	rsp, err := gc.resty.R().Get(fmt.Sprintf("changes/%s", escapeName(changeID)))
	if err = parseRestyResponse(rsp, err); err != nil {
		return nil, errors.Wrap(err, "unable to get change")
	}

	var change Change
	if err := decodeGerritResponse(rsp.String(), &change); err != nil {
		return nil, errors.Wrap(err, "unable to decode change from body")
	}

	return &change, nil
}
