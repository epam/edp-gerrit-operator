package gerrit

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

func TestComponentService_Configure_Errors(t *testing.T) {
	t.Parallel()

	groupsAbsent := func(gc *gerritClientMocks.ClientInterface) {
		gc.On("GroupExists", mock.Anything).Return(false, nil)
	}
	createGroupFails := func(groupName string) func(*pmock.PlatformService, *gerritClientMocks.ClientInterface) {
		return func(_ *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
			groupsAbsent(gc)
			gc.On("CreateGroup", groupName, mock.Anything, true).Return(nil, assert.AnError)
		}
	}

	tests := []struct {
		name string
		// fail registers the failing call. The first match of a mock wins.
		fail    func(ps *pmock.PlatformService, gc *gerritClientMocks.ClientInterface)
		wantErr string
	}{
		{
			name: "REST API URL",
			fail: func(ps *pmock.PlatformService, _ *gerritClientMocks.ClientInterface) {
				ps.On("GetExternalEndpoint", mock.Anything, mock.Anything).Return("", "", assert.AnError)
			},
			wantErr: "failed to get Gerrit REST API URL",
		},
		{
			name: "admin password",
			fail: func(ps *pmock.PlatformService, _ *gerritClientMocks.ClientInterface) {
				ps.On("GetSecretData", namespace, "name-admin-password").Return(nil, assert.AnError)
			},
			wantErr: "failed to get Gerrit admin password",
		},
		{
			name: "REST client",
			fail: func(_ *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
				gc.On("InitNewRestClient", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(assert.AnError)
			},
			wantErr: "failed to initialize Gerrit REST client",
		},
		{
			name: "owner of the site files",
			fail: func(ps *pmock.PlatformService, _ *gerritClientMocks.ClientInterface) {
				ps.On("ExecInPod", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil, assert.AnError)
			},
			wantErr: "failed to exec command",
		},
		{
			name: "read of the first group",
			fail: func(_ *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
				gc.On("GroupExists", spec.GerritCIToolsGroupName).Return(false, assert.AnError)
			},
			wantErr: `failed to check Gerrit group "Continuous Integration Tools"`,
		},
		{
			name: "read of the second group",
			fail: func(_ *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
				gc.On("GroupExists", spec.GerritProjectBootstrappersGroupName).Return(false, assert.AnError)
			},
			wantErr: `failed to check Gerrit group "Project Bootstrappers"`,
		},
		{
			name:    "create of Continuous Integration Tools",
			fail:    createGroupFails(spec.GerritCIToolsGroupName),
			wantErr: `failed to create Gerrit group "Continuous Integration Tools"`,
		},
		{
			name:    "create of Project Bootstrappers",
			fail:    createGroupFails(spec.GerritProjectBootstrappersGroupName),
			wantErr: `failed to create Gerrit group "Project Bootstrappers"`,
		},
		{
			name:    "create of Developers",
			fail:    createGroupFails(spec.GerritProjectDevelopersGroupName),
			wantErr: `failed to create Gerrit group "Developers"`,
		},
		{
			name:    "create of ReadOnly",
			fail:    createGroupFails(spec.GerritReadOnlyGroupName),
			wantErr: `failed to create Gerrit group "ReadOnly"`,
		},
		{
			name: "All-Projects",
			fail: func(_ *pmock.PlatformService, gc *gerritClientMocks.ClientInterface) {
				groupsAbsent(gc)
				gc.On("InitAllProjects", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(assert.AnError)
			},
			wantErr: "failed to initialize Gerrit All-Projects",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ps := &pmock.PlatformService{}
			gc := &gerritClientMocks.ClientInterface{}
			tt.fail(ps, gc)

			ps.On("GetExternalEndpoint", mock.Anything, mock.Anything).Return("", "", nil)
			ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			ps.On("GetSecretData", mock.Anything, mock.Anything).
				Return(map[string][]byte{password: []byte(testStoredPassword)}, nil)
			ps.On("GetPods", mock.Anything, mock.Anything).Return(&coreV1Api.PodList{Items: make([]coreV1Api.Pod, 1)}, nil)
			ps.On("ExecInPod", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil, nil)
			gc.On("InitNewRestClient", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			gc.On("CheckCredentials").Return(http.StatusOK, nil)
			gc.On("GroupExists", mock.Anything).Return(true, nil)
			gc.On("CreateGroup", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)

			err := ComponentService{PlatformService: ps, gerritClient: gc}.Configure(CreateGerritInstance())
			require.ErrorIs(t, err, assert.AnError)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.NotContains(t, err.Error(), testStoredPassword)
		})
	}
}

func TestComponentService_ExposeConfiguration_PatchError(t *testing.T) {
	t.Parallel()

	env := newExposeEnv(t, ciUserSecret(storedCiUserPassword))
	env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	env.service.client = fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return assert.AnError
		},
	}).Build()

	err := env.expose()
	require.ErrorIs(t, err, assert.AnError)
	assert.ErrorContains(t, err, "couldn't update annotations")
}

func TestComponentService_ExposeConfiguration_KeycloakAnnotation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := newExposeEnv(t, ciUserSecret(storedCiUserPassword))
	env.gerritClient.On("AddUserToGroups", mock.Anything, mock.Anything).Return(nil)
	env.instance.Spec.KeycloakSpec.Enabled = true

	require.NoError(t, env.expose())

	_, err := env.secret("name-is-credentials")
	require.NoError(t, err)

	stored := &gerritApi.Gerrit{}
	require.NoError(t, env.service.client.Get(ctx, client.ObjectKeyFromObject(env.instance), stored))
	assert.Equal(t, map[string]string{
		"edp.epam.com/ci-credentials":     "name-ciuser-password",
		"edp.epam.com/argocd-credentials": "name-argocd-password",
		"edp.epam.com/is-credentials":     "name-is-credentials",
	}, stored.Annotations)
}

func TestComponentService_exposeArgoCDConfiguration_ReadSecretError(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	ps.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", namespace, "name-argocd-password").Return(nil, assert.AnError)

	svc := ComponentService{PlatformService: ps}

	err := svc.exposeArgoCDConfiguration(context.Background(), CreateGerritInstance())
	require.ErrorIs(t, err, assert.AnError)
	assert.ErrorContains(t, err, "failed to get secret name-argocd-password")
}
