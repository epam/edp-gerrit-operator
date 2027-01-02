package gerrit

import (
	"context"
	"fmt"
	"slices"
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
	setupErr    error
	setups      int
	hasSetup    bool
	hasSetupErr error
}

func newSetupEnv(t *testing.T, state gerritApi.AllProjectsSetupState, groups ...string) *setupEnv {
	t.Helper()

	instance := CreateGerritInstance()
	instance.Status.Status = spec.StatusReady
	instance.Status.AllProjectsSetup = state

	env := &setupEnv{groups: groups, gerrit: &gerritClientMocks.ClientInterface{}}
	env.client, _ = storeGerrit(t, instance)

	requirePending := func() {
		assert.Equal(t, setupPending, readGerrit(t, env.client).Status.AllProjectsSetup)
	}

	env.gerrit.On("GroupExists", mock.Anything).Return(func(group string) bool {
		return slices.Contains(env.groups, group)
	}, nil)
	env.gerrit.On("InitAllProjects").Return(func() error {
		requirePending()

		env.setups++
		env.hasSetup = env.setupErr == nil

		return env.setupErr
	})
	env.gerrit.On("HasAllProjectsSetup").Return(func() (bool, error) { return env.hasSetup, env.hasSetupErr })

	ps := &pmock.PlatformService{}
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
	assert.Equal(t, 1, env.setups)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 1, env.setups)
}

func TestComponentService_Configure_AllProjectsSetupFails(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.acceptGroups()
	env.setupErr = assert.AnError

	for try := 1; try <= 2; try++ {
		require.ErrorIs(t, env.configure(t), assert.AnError)
		assert.Equal(t, setupPending, env.state(t))
		assert.Equal(t, defaultGroupNames(), env.groups)
		assert.Equal(t, try, env.setups)
	}

	env.setupErr = nil

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 3, env.setups)
}

func TestComponentService_Configure_GroupCreationStops(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", "Developers", mock.Anything, true).Return(nil, assert.AnError).Once()
	env.acceptGroups()

	require.ErrorIs(t, env.configure(t), assert.AnError)
	assert.Equal(t, setupPending, env.state(t))
	assert.Zero(t, env.setups)

	require.NoError(t, env.configure(t))
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, defaultGroupNames(), env.created)
	assert.Equal(t, 1, env.setups)
}

func TestComponentService_Configure_AllProjectsSetupOfOlderOperator(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		groups      []string
		noSetup     bool
		wantCreated []string
		wantSetups  int
	}{
		{name: "groups exist", groups: defaultGroupNames()},
		{name: "setup stopped after the groups", groups: defaultGroupNames(), noSetup: true, wantSetups: 1},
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
			noSetup:     true,
			wantCreated: []string{"Project Bootstrappers", "Developers", "ReadOnly"},
			wantSetups:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, "", tt.groups...)
			env.hasSetup = !tt.noSetup
			env.acceptGroups()

			require.NoError(t, env.configure(t))
			assert.Equal(t, setupComplete, env.state(t))
			assert.Equal(t, tt.wantCreated, env.created)
			assert.Equal(t, tt.wantSetups, env.setups)
		})
	}
}

func TestComponentService_Configure_AbsentGroup(t *testing.T) {
	t.Parallel()

	for _, group := range defaultGroupNames() {
		t.Run(group, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, setupComplete, without(defaultGroupNames(), group)...)
			env.hasSetup = true
			env.acceptGroups()

			require.NoError(t, env.configure(t))
			assert.Equal(t, []string{group}, env.created)
			assert.Equal(t, setupComplete, env.state(t))
			assert.Zero(t, env.setups)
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
	assert.Equal(t, 1, env.setups)
}

func TestComponentService_Configure_NewGerritWithDefaultGroup(t *testing.T) {
	t.Parallel()

	for _, state := range []gerritApi.AllProjectsSetupState{"", setupComplete} {
		for _, groups := range [][]string{{"Developers"}, defaultGroupNames()} {
			t.Run(fmt.Sprintf("state %q, %d groups", state, len(groups)), func(t *testing.T) {
				t.Parallel()

				env := newSetupEnv(t, state, groups...)
				env.acceptGroups()

				for range 2 {
					require.NoError(t, env.configure(t))
					assert.Equal(t, setupComplete, env.state(t))
					assert.ElementsMatch(t, defaultGroupNames(), env.groups)
					assert.Equal(t, 1, env.setups)
				}
			})
		}
	}
}

func TestComponentService_Configure_AllProjectsIsNotRead(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, setupComplete, defaultGroupNames()...)
	env.hasSetupErr = assert.AnError

	err := env.configure(t)
	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "failed to check the setup of Gerrit All-Projects")
	assert.Equal(t, setupComplete, env.state(t))
	assert.Zero(t, env.setups)
}

func TestComponentService_Configure_GroupAlreadyExists(t *testing.T) {
	t.Parallel()

	env := newSetupEnv(t, "")
	env.gerrit.On("CreateGroup", mock.Anything, mock.Anything, true).
		Return(nil, gerritClient.AlreadyExistsError("already exists"))

	require.NoError(t, env.configure(t))
	env.gerrit.AssertNumberOfCalls(t, "CreateGroup", 4)
	assert.Equal(t, setupComplete, env.state(t))
	assert.Equal(t, 1, env.setups)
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
			env.hasSetup = true
			older := readGerrit(t, env.client)

			newer := older.DeepCopy()
			newer.Status.AllProjectsSetup = tt.stored
			require.NoError(t, env.client.Status().Update(context.Background(), newer))

			err := env.service.Configure(context.Background(), older)
			require.True(t, k8sErrors.IsConflict(err), "error: %v", err)
			assert.Equal(t, tt.stored, env.state(t))
			assert.Equal(t, tt.older, older.Status.AllProjectsSetup)
			assert.Zero(t, env.setups)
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
		name       string
		groups     []string
		funcs      interceptor.Funcs
		wantErr    string
		wantState  gerritApi.AllProjectsSetupState
		wantSetups int
	}{
		{name: "start is refused", funcs: patch(1, assert.AnError), wantErr: assert.AnError.Error()},
		{name: "CRD has no state", funcs: patch(1, nil), wantErr: "CRD"},
		{name: "CRD has no state and Gerrit is configured", groups: defaultGroupNames(), funcs: patch(1, nil)},
		{
			name:       "end is refused",
			funcs:      patch(2, assert.AnError),
			wantErr:    assert.AnError.Error(),
			wantState:  setupPending,
			wantSetups: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newSetupEnv(t, "", tt.groups...)
			env.hasSetup = len(tt.groups) > 0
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
			assert.Equal(t, tt.wantSetups, env.setups)
			assert.Equal(t, tt.wantSetups > 0, len(env.created) > 0)
		})
	}
}
