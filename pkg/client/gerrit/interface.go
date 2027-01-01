package gerrit

import (
	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

type ClientInterface interface {
	SetProjectParent(projectName, parentName string) error
	DeleteAccessRights(projectName string, permissions []AccessInfo) error
	UpdateAccessRights(projectName string, permissions []AccessInfo) error
	AddAccessRights(projectName string, permissions []AccessInfo) error
	CreateGroup(name, description string, visibleToAll bool) (*Group, error)
	UpdateGroup(groupID, description string, visibleToAll bool) error
	AddUserToGroup(groupName, username string) (accountNumber int, err error)
	DeleteUserFromGroup(groupName, username string) error
	CreateProject(prj *Project) error
	GetProject(name string) (*Project, error)
	UpdateProject(prj *Project) error
	DeleteProject(name string) error
	ListProjects(_type string) ([]Project, error)
	ListProjectBranches(projectName string) ([]Branch, error)
	ChangeAbandon(changeID string) error
	ChangeGet(changeID string) (*Change, error)
	InitNewRestClient(instance *gerritApi.Gerrit, url string, user string, password string) error
	CheckCredentials() (int, error)
	InitAdminUser(instance *gerritApi.Gerrit, platformService platform.PlatformService, GerritScriptsPath string, podName string) error
	GroupExists(groupName string) (bool, error)
	InitAllProjects(instance *gerritApi.Gerrit, platformService platform.PlatformService, GerritScriptsPath string,
		podName string) error
	CreateUser(username string, password string, fullName string) error
	ReplacePassword(url string, username string, currentPassword string, newPassword string) error
	AddUserToGroups(userName string, groupNames []string) error
}
