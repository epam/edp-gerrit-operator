package gerrit

import (
	_ "embed"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"

	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

const (
	allProjects          = "All-Projects"
	allProjectsConfigRef = "refs/meta/config"
	groupsFile           = "groups"
	projectFile          = "project.config"
	webhooksFile         = "webhooks.config"

	// adminEmail is the email of the admin account. Gerrit refuses a commit with an email that the account does not have.
	adminEmail = "admin@example.com"
)

var (
	//go:embed allprojects/project.config
	projectConfig string

	//go:embed allprojects/webhooks.config
	webhooksConfig string
)

// groupLine is a line of the groups file, which gives the UUID of each group name in project.config.
type groupLine struct {
	uuid, name string
}

// InitAllProjects pushes the access rules, the labels, the groups and the webhooks of the platform to All-Projects.
// It changes nothing in Gerrit when All-Projects has them.
func (gc *Client) InitAllProjects() error {
	groups, err := gc.allProjectsGroups()
	if err != nil {
		return err
	}

	gitClient, removeClones, err := gc.newGitClient()
	if err != nil {
		return err
	}

	defer removeClones()

	err = commitAllProjectsConfig(gitClient, groups)
	if errors.Is(err, git.ErrNothingToCommit) {
		return nil
	}

	if err != nil {
		return err
	}

	// A new Gerrit does not permit this push to its administrators.
	err = gc.AddAccessRights(allProjects, []AccessInfo{{
		RefPattern:     allProjectsConfigRef,
		PermissionName: "push",
		GroupName:      spec.GerritAdministratorsGroup,
		Action:         "ALLOW",
	}})
	if err != nil {
		return errors.Wrapf(err, "unable to permit the push to %s of %s", allProjectsConfigRef, allProjects)
	}

	// Gerrit stores the right as a commit in the same ref. A push of the earlier clone is not a fast-forward.
	if err = commitAllProjectsConfig(gitClient, groups); err != nil {
		return err
	}

	_, err = gitClient.Push(allProjects, "origin", "HEAD:"+allProjectsConfigRef)

	return errors.Wrapf(err, "unable to push the configuration of %s", allProjects)
}

// HasAllProjectsSetup looks for the CI user, webhooks.config and the label Verified: no controller makes them before
// the setup. An All-Projects of an old operator has no webhooks.config.
func (gc *Client) HasAllProjectsSetup() (bool, error) {
	ciUserExists, err := gc.userExists(spec.GerritDefaultCiUserUser)
	if err != nil || ciUserExists {
		return ciUserExists, err
	}

	gitClient, removeClones, err := gc.newGitClient()
	if err != nil {
		return false, err
	}

	defer removeClones()

	clonePath, err := gitClient.CloneRef(allProjects, allProjectsConfigRef)
	if err != nil {
		return false, errors.Wrapf(err, "unable to clone %s", allProjects)
	}

	webhooks, err := readConfigFile(clonePath, webhooksFile)
	if err != nil {
		return false, err
	}

	config, err := readConfigFile(clonePath, projectFile)
	if err != nil {
		return false, err
	}

	return webhooks != "" || strings.Contains(config, `[label "Verified"]`), nil
}

func (gc *Client) newGitClient() (gitClient *git.Client, removeClones func(), err error) {
	workDir, err := os.MkdirTemp("", "all-projects-")
	if err != nil {
		return nil, nil, errors.Wrap(err, "unable to create the work directory")
	}

	removeClones = func() {
		if removeErr := os.RemoveAll(workDir); removeErr != nil {
			log.Error(removeErr, "unable to remove the work directory", "path", workDir)
		}
	}

	return git.New(gc.resty.HostURL, workDir, gc.resty.UserInfo.Username, gc.resty.UserInfo.Password), removeClones, nil
}

func readConfigFile(clonePath, file string) (string, error) {
	content, err := os.ReadFile(filepath.Join(clonePath, file))
	if err != nil && !os.IsNotExist(err) {
		return "", errors.Wrapf(err, "unable to read %s of %s", file, allProjects)
	}

	return string(content), nil
}

// commitAllProjectsConfig commits the configuration in a new clone.
// It returns git.ErrNothingToCommit if All-Projects has the configuration.
func commitAllProjectsConfig(gitClient *git.Client, groups []groupLine) error {
	clonePath, err := gitClient.CloneRef(allProjects, allProjectsConfigRef)
	if err != nil {
		return errors.Wrapf(err, "unable to clone %s", allProjects)
	}

	currentGroups, err := readConfigFile(clonePath, groupsFile)
	if err != nil {
		return err
	}

	contents := map[string]string{
		projectFile:  projectConfig,
		webhooksFile: webhooksConfig,
		groupsFile:   updateGroups(currentGroups, groups),
	}

	for file, content := range contents {
		if err = gitClient.SetFileContents(allProjects, file, content); err != nil {
			return errors.Wrapf(err, "unable to write the configuration of %s", allProjects)
		}
	}

	err = gitClient.Commit(allProjects, "Uploaded KRCI Gerrit config", slices.Collect(maps.Keys(contents)),
		&git.User{Name: "Admin", Email: adminEmail})

	return errors.Wrapf(err, "unable to commit the configuration of %s", allProjects)
}

// allProjectsGroups returns the groups of project.config that Gerrit does not write to the groups file itself.
func (gc *Client) allProjectsGroups() ([]groupLine, error) {
	groups := []groupLine{{uuid: "global:Change-Owner", name: "Change Owner"}}

	for _, name := range []string{
		spec.GerritCIToolsGroupName,
		spec.GerritProjectBootstrappersGroupName,
		spec.GerritProjectDevelopersGroupName,
		spec.GerritReadOnlyGroupName,
	} {
		uuid, err := gc.getGroupUuid(name)
		if err != nil {
			return nil, err
		}

		if uuid == "" {
			return nil, errors.Errorf("group %s is not in Gerrit", name)
		}

		groups = append(groups, groupLine{uuid: uuid, name: name})
	}

	return groups, nil
}

// updateGroups adds the absent groups to current and removes the lines that have another UUID or another name for them.
func updateGroups(current string, groups []groupLine) string {
	absent := slices.Clone(groups)

	var updated strings.Builder

	for line := range strings.Lines(current) {
		line = strings.TrimSuffix(line, "\n")
		uuid, name, _ := strings.Cut(line, "\t")
		stored := groupLine{uuid: strings.TrimSpace(uuid), name: strings.TrimSpace(name)}

		outdated := slices.ContainsFunc(groups, func(group groupLine) bool {
			return group != stored && (group.uuid == stored.uuid || group.name == stored.name)
		})
		if outdated {
			continue
		}

		absent = slices.DeleteFunc(absent, func(group groupLine) bool { return group == stored })

		updated.WriteString(line + "\n")
	}

	for _, group := range absent {
		updated.WriteString(group.uuid + "\t" + group.name + "\n")
	}

	return updated.String()
}
