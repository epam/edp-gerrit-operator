package gerrit

import (
	"github.com/pkg/errors"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

func (s ComponentService) GetGitClient(instance *gerritApi.Gerrit, workDir string) (*git.Client, error) {
	gerritAdminPassword, err := s.getGerritAdminPassword(instance)
	if err != nil {
		return nil, errors.Wrapf(err, "Failed to get Gerrit admin password from secret for %s/%s", instance.Namespace, instance.Name)
	}

	gerritApiUrl, err := s.getGerritRestApiUrl(instance)
	if err != nil {
		return nil, errors.Wrapf(err, "Failed to get Gerrit REST API URL %s/%s", instance.Namespace, instance.Name)
	}

	return git.New(gerritApiUrl, workDir, spec.GerritDefaultAdminUser, gerritAdminPassword), nil
}
