package gerrit

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	setupPending  = gerritApi.AllProjectsSetupPending
	setupComplete = gerritApi.AllProjectsSetupComplete
)

func configuredGerrit() *gerritApi.Gerrit {
	instance := CreateGerritInstance()
	instance.Status.AllProjectsSetup = setupComplete

	return instance
}

func storeGerrit(t *testing.T, instance *gerritApi.Gerrit) (client.WithWatch, *gerritApi.Gerrit) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(instance).WithObjects(instance).Build()

	return cl, readGerrit(t, cl)
}

func readGerrit(t *testing.T, cl client.Client) *gerritApi.Gerrit {
	t.Helper()

	instance := &gerritApi.Gerrit{}
	require.NoError(t, cl.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, instance))

	return instance
}

type setupEnv struct {
	service ComponentService
	client  client.WithWatch
	gerrit  *gerritClientMocks.ClientInterface

	groups      []string
	created     []string
	scriptErr   error
	scripts     int
	loginStatus int
}

func newSetupEnv(t *testing.T, state gerritApi.AllProjectsSetupState, groups ...string) *setupEnv {
	t.Helper()

	instance := CreateGerritInstance()
	instance.Status.Status = spec.StatusReady
	instance.Status.AllProjectsSetup = state

	env := &setupEnv{groups: groups, gerrit: &gerritClientMocks.ClientInterface{}, loginStatus: http.StatusOK}
	env.client, _ = storeGerrit(t, instance)

	requirePending := func() {
		assert.Equal(t, setupPending, readGerrit(t, env.client).Status.AllProjectsSetup)
	}

	env.gerrit.On("CheckCredentials").Return(func() int { return env.loginStatus }, nil)
	env.gerrit.On("GroupExists", mock.Anything).Return(func(group string) bool {
		return slices.Contains(env.groups, group)
	}, nil)
	env.gerrit.On("InitAllProjects", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(func(*gerritApi.Gerrit, platform.PlatformService, string, string) error {
			requirePending()

			env.scripts++

			return env.scriptErr
		})

	ps := &pmock.PlatformService{}
	ps.On("ExecInPod", mock.Anything, mock.Anything, mock.Anything).Return(strings.NewReader(""), nil, nil)
	expectConfigure(ps, env.gerrit)

	env.service = ComponentService{PlatformService: ps, gerritClient: env.gerrit, client: env.client}

	return env
}

func (e *setupEnv) acceptGroups() {
	e.gerrit.On("CreateGroup", mock.Anything, mock.Anything, true).
		Run(func(args mock.Arguments) {
			e.groups = append(e.groups, args.String(0))
			e.created = append(e.created, args.String(0))
		}).
		Return(nil, nil)
}

func (e *setupEnv) configure(t *testing.T) error {
	t.Helper()

	return e.service.Configure(context.Background(), readGerrit(t, e.client))
}

func (e *setupEnv) state(t *testing.T) gerritApi.AllProjectsSetupState {
	t.Helper()

	return readGerrit(t, e.client).Status.AllProjectsSetup
}

func defaultGroupNames() []string {
	return []string{"Continuous Integration Tools", "Project Bootstrappers", "Developers", "ReadOnly"}
}

func without(groups []string, absent string) []string {
	return slices.DeleteFunc(groups, func(group string) bool { return group == absent })
}

func TestComponentService_Configure_AllProjectsSetupRunsOnce(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", "Continuous Integration Tools", mock.Anything, true).
		Run(func(mock.Arguments) {
			assert.Equal(t, setupPending, env.state(t))

			env.groups = append(env.groups, "Continuous Integration Tools")
		}).
		Return(nil, nil)
	env.acceptGroups()

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, defaultGroupNames(), env.groups)
	assert.Equal(t, 1, env.scripts)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 1, env.scripts)
}

func TestComponentService_Configure_AllProjectsSetupFails(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.acceptGroups()
	env.scriptErr = assert.AnError

	for try := 1; try <= 2; try++ {
		require.ErrorIs(t, env.configure(t), assert.AnError)
		assert.Equal(t, setupPending, env.state(t))
		assert.Equal(t, defaultGroupNames(), env.groups)
		assert.Equal(t, try, env.scripts)
	}

	env.scriptErr = nil

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 3, env.scripts)
}

func TestComponentService_Configure_GroupCreationStops(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", "Developers", mock.Anything, true).Return(nil, assert.AnError).Once()
	env.acceptGroups()

	require.ErrorIs(t, env.configure(t), assert.AnError)
	assert.Equal(t, setupPending, env.state(t))
	assert.Zero(t, env.scripts)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, defaultGroupNames(), env.created)
	assert.Equal(t, 1, env.scripts)
}

func TestComponentService_Configure_AllProjectsSetupOfOlderOperator(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		groups      []string
		wantCreated []string
		wantScripts int
	}{
		{name: "groups exist", groups: defaultGroupNames()},
		{
			name:        "first group is deleted",
			groups:      without(defaultGroupNames(), "Continuous Integration Tools"),
			wantCreated: []string{"Continuous Integration Tools"},
		},
		{
			name:        "second group is deleted",
			groups:      without(defaultGroupNames(), "Project Bootstrappers"),
			wantCreated: []string{"Project Bootstrappers"},
		},
		{
			name:        "version with no group Developers and ReadOnly",
			groups:      []string{"Continuous Integration Tools", "Project Bootstrappers"},
			wantCreated: []string{"Developers", "ReadOnly"},
		},
		{
			name:        "setup stopped after the first group",
			groups:      []string{"Continuous Integration Tools"},
			wantCreated: []string{"Project Bootstrappers", "Developers", "ReadOnly"},
			wantScripts: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, "", tt.groups...)
			env.acceptGroups()

			require.NoError(t, env.configure(t))
			assert.Equal(t, setupComplete, env.state(t))
			assert.Equal(t, tt.wantCreated, env.created)
			assert.Equal(t, tt.wantScripts, env.scripts)
		})
	}
}

func TestComponentService_Configure_AbsentGroup(t *testing.T) {
	t.Parallel()

	for _, group := range defaultGroupNames() {
		t.Run(group, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, setupComplete, without(defaultGroupNames(), group)...)
			env.acceptGroups()

			require.NoError(t, env.configure(t))
			assert.Equal(t, []string{group}, env.created)
			assert.Equal(t, setupComplete, env.state(t))
			assert.Zero(t, env.scripts)
		})
	}
}

// The Gerrit object stays when the volume of Gerrit is replaced.
func TestComponentService_Configure_NewGerritDataAfterCompleteSetup(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, setupComplete)
	env.acceptGroups()

	require.NoError(t, env.configure(t))
	assert.Equal(t, defaultGroupNames(), env.created)
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 1, env.scripts)
}

func TestComponentService_Configure_NewGerritWithDefaultGroup(t *testing.T) {
	t.Parallel()

	for _, state := range []gerritApi.AllProjectsSetupState{"", setupComplete} {
		t.Run("state "+string(state), func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, state, "Developers")
			env.loginStatus = http.StatusUnauthorized
			env.gerrit.On("ReplacePassword", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			env.acceptGroups()

			require.NoError(t, env.configure(t))
			assert.Equal(t, setupComplete, env.state(t))
			assert.Equal(t, without(defaultGroupNames(), "Developers"), env.created)
			assert.Equal(t, 1, env.scripts)
		})
	}
}

// The initial password can work again in a configured Gerrit, after a manual reset of the admin account.
func TestComponentService_Configure_AdminResetKeepsAllProjects(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "", defaultGroupNames()...)
	env.loginStatus = http.StatusUnauthorized
	env.gerrit.On("ReplacePassword", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Zero(t, env.scripts)
}

// The next reconcile does not see that the Gerrit is new: nothing may fail between the two steps.
func TestComponentService_Configure_SiteOwnerBeforeAdminPassword(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	onPodCommand(ps, findWrongOwner).Return(nil, nil, assert.AnError)

	gc := &gerritClientMocks.ClientInterface{}
	gc.On("CheckCredentials").Return(http.StatusUnauthorized, nil)
	expectConfigure(ps, gc)

	err := ComponentService{PlatformService: ps, gerritClient: gc}.Configure(context.Background(), CreateGerritInstance())
	require.ErrorIs(t, err, assert.AnError)
	gc.AssertNotCalled(t, "ReplacePassword", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestComponentService_Configure_GroupAlreadyExists(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", mock.Anything, mock.Anything, true).
		Return(nil, gerritClient.AlreadyExistsError("already exists"))

	require.NoError(t, env.configure(t))
	env.gerrit.AssertNumberOfCalls(t, "CreateGroup", 4)
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 1, env.scripts)
}

func TestComponentService_Configure_AllProjectsSetupOutdatedInstance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		older  gerritApi.AllProjectsSetupState
		stored gerritApi.AllProjectsSetupState
	}{
		{name: "setup started", older: "", stored: setupPending},
		{name: "setup ended", older: setupPending, stored: setupComplete},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, tt.older, defaultGroupNames()...)
			older := readGerrit(t, env.client)

			newer := older.DeepCopy()
			newer.Status.AllProjectsSetup = tt.stored
			require.NoError(t, env.client.Status().Update(context.Background(), newer))

			err := env.service.Configure(context.Background(), older)
			require.True(t, k8sErrors.IsConflict(err), "error: %v", err)
			assert.Equal(t, tt.stored, env.state(t))
			assert.Equal(t, tt.older, older.Status.AllProjectsSetup)
			assert.Zero(t, env.scripts)
		})
	}
}

func TestComponentService_Configure_InstanceChangesInSetup(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", mock.Anything, mock.Anything, true).
		Run(func(mock.Arguments) {
			newer := readGerrit(t, env.client)
			newer.Labels = map[string]string{"changed": "true"}
			assert.NoError(t, env.client.Update(context.Background(), newer))
		}).
		Return(nil, nil)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, map[string]string{"changed": "true"}, readGerrit(t, env.client).Labels)
}

func TestComponentService_Configure_AllProjectsSetupStateIsNotStored(t *testing.T) {
	t.Parallel()

	patch := func(failAt int, err error) interceptor.Funcs {
		calls := 0

		return interceptor.Funcs{SubResourcePatch: func(ctx context.Context, cl client.Client, subResource string,
			obj client.Object, p client.Patch, opts ...client.SubResourcePatchOption,
		) error {
			calls++
			if calls != failAt {
				return cl.SubResource(subResource).Patch(ctx, obj, p, opts...)
			}

			if err == nil {
				// The API server drops a field that the CRD does not have.
				obj.(*gerritApi.Gerrit).Status.AllProjectsSetup = ""
			}

			return err
		}}
	}

	tests := []struct {
		name        string
		groups      []string
		funcs       interceptor.Funcs
		wantErr     string
		wantState   gerritApi.AllProjectsSetupState
		wantScripts int
	}{
		{name: "start is refused", funcs: patch(1, assert.AnError), wantErr: assert.AnError.Error()},
		{name: "CRD has no state", funcs: patch(1, nil), wantErr: "CRD"},
		{name: "CRD has no state and Gerrit is configured", groups: defaultGroupNames(), funcs: patch(1, nil)},
		{
			name:        "end is refused",
			funcs:       patch(2, assert.AnError),
			wantErr:     assert.AnError.Error(),
			wantState:   setupPending,
			wantScripts: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, "", tt.groups...)
			env.acceptGroups()
			env.service.client = interceptor.NewClient(env.client, tt.funcs)

			instance := readGerrit(t, env.client)

			err := env.service.Configure(context.Background(), instance)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantState, env.state(t))
			assert.Equal(t, tt.wantState, instance.Status.AllProjectsSetup)
			assert.Equal(t, tt.wantScripts, env.scripts)
			assert.Equal(t, tt.wantScripts > 0, len(env.created) > 0)
		})
	}
}
