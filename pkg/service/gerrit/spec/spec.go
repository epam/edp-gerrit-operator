package spec

const (
	// Port = 8080.
	Port = 8080

	// LivenessProbeDelay = 180.
	LivenessProbeDelay = 180

	// ReadinessProbeDelay = 60.
	ReadinessProbeDelay = 60

	// MemoryRequest = "500Mi".
	MemoryRequest = "500Mi"

	// StatusInstall = "installing".
	StatusInstall = "installing"

	// StatusCreated = "created".
	StatusCreated = "created"

	// StatusReady = "ready".
	StatusReady = "ready"

	// StatuseExposeConf = "exposing config".
	StatuseExposeConf = "exposing config"

	GerritDefaultAdminUser = "admin"

	GerritRestApiUrlPath = "a/"

	GerritPort = "8080"

	GerritCIToolsGroupName = "Continuous Integration Tools"

	GerritCIToolsGroupDescription = "Contains CI tools that get +2/-2 access on reviews"

	GerritProjectDevelopersGroupName = "Developers"

	GerritReadOnlyGroupName = "ReadOnly"

	GerritProjectDevelopersGroupNameDescription = "Grant access to all projects in Gerrit"

	GerritProjectBootstrappersGroupName = "Project Bootstrappers"

	GerritProjectBootstrappersGroupDescription = "Grants all the permissions needed to set up a new project"

	GerritAdministratorsGroup = "Administrators"

	GerritDefaultCiUserUser = "edp-ci"

	GerritArgoUser = "argocd"

	GerritAdminSecretPostfix = "admin-password"

	// GerritAdminTokenSecretPostfix is also in the workload templates of the chart.
	GerritAdminTokenSecretPostfix = "admin-token"

	GerritDefaultCiUserSecretPostfix = "ciuser-password"

	// GitServerSecretName follows the platform naming convention ci-<gitProvider>.
	GitServerSecretName = "ci-gerrit"

	GerritArgoUserSecretPostfix = "argocd-password"

	EdpAnnotationsPrefix = "edp.epam.com"

	EdpCiUserSuffix string = "ci-credentials"

	EdpArgoUserSuffix string = "argocd-credentials"
)
