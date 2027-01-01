package gerritproject

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilRuntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const syncTestTimeout = 30 * time.Second

type runnableRecorder struct {
	ctrl.Manager
	funcs []manager.RunnableFunc
}

func (r *runnableRecorder) Add(runnable manager.Runnable) error {
	if fn, ok := runnable.(manager.RunnableFunc); ok {
		r.funcs = append(r.funcs, fn)
	}

	return nil
}

func TestSyncBackendProjectsTick(t *testing.T) {
	scheme := runtime.NewScheme()
	utilRuntime.Must(gerritApi.AddToScheme(scheme))
	utilRuntime.Must(coreV1Api.AddToScheme(scheme))

	g := gerritApi.Gerrit{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "ns", Name: "ger1",
		},
	}

	prj := gerritApi.GerritProject{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "ns", Name: "prj1",
			OwnerReferences: []metaV1.OwnerReference{
				{
					Kind: g.Kind,
					UID:  g.UID,
				},
			},
		},
		Spec: gerritApi.GerritProjectSpec{Name: "sprj1"},
	}

	cl := fake.NewClientBuilder().WithStatusSubresource(&gerritApi.Gerrit{}, &gerritApi.GerritProject{}).WithScheme(scheme).WithRuntimeObjects(&g, &prj).Build()
	serviceMock := gmock.Interface{}
	clientMock := gerritClientMocks.ClientInterface{}

	serviceMock.On("GetRestClient", &g).Return(&clientMock, nil)

	logger := commonmock.NewLogr()

	rcn := Reconcile{
		client:  cl,
		log:     logger,
		service: &serviceMock,
	}

	clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{
		{
			Name: "alphabet/google",
		},
	}, nil)
	clientMock.On("ListProjectBranches", "alphabet/google").Return([]gerritClient.Branch{
		{
			Ref: "test",
		},
	}, nil)

	if err := rcn.syncBackendProjectsTick(context.Background()); err != nil {
		t.Fatal(err)
	}

	var k8sGerritProject gerritApi.GerritProject
	if err := cl.Get(context.Background(), types.NamespacedName{Name: "ger1-alphabet-google", Namespace: g.Namespace},
		&k8sGerritProject); err != nil {
		t.Fatal(err)
	}

	if k8sGerritProject.Spec.Name != "alphabet/google" {
		t.Fatalf("wrong gerrit project name: %s", k8sGerritProject.Spec.Name)
	}

	assert.Equal(t, "gerrit-project-sync", k8sGerritProject.Labels["app.edp.epam.com/created-by"])

	serviceMock.AssertExpectations(t)
	clientMock.AssertExpectations(t)
}

func TestSyncBackendProjectsTick_BranchesFailure(t *testing.T) {
	scheme := runtime.NewScheme()
	utilRuntime.Must(gerritApi.AddToScheme(scheme))
	utilRuntime.Must(coreV1Api.AddToScheme(scheme))

	g := gerritApi.Gerrit{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "ns", Name: "ger1",
		},
	}

	prj := gerritApi.GerritProject{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "ns", Name: "prj1",
			OwnerReferences: []metaV1.OwnerReference{
				{
					Kind: g.Kind,
					UID:  g.UID,
				},
			},
		},
		Spec: gerritApi.GerritProjectSpec{Name: "sprj1"},
	}

	cl := fake.NewClientBuilder().WithStatusSubresource(&gerritApi.Gerrit{}, &gerritApi.GerritProject{}).WithScheme(scheme).WithRuntimeObjects(&g, &prj).Build()
	serviceMock := gmock.Interface{}
	clientMock := gerritClientMocks.ClientInterface{}

	serviceMock.On("GetRestClient", &g).Return(&clientMock, nil)

	logger := commonmock.NewLogr()

	rcn := Reconcile{
		client:  cl,
		log:     logger,
		service: &serviceMock,
	}

	clientMock.On("ListProjects", "CODE").Return([]gerritClient.Project{
		{
			Name: "alphabet",
		},
	}, nil)
	clientMock.On("ListProjectBranches", "alphabet").Return(nil, errors.New("list branches fatal"))

	err := rcn.syncBackendProjectsTick(context.Background())
	if err == nil {
		t.Fatal("no error returned")
	}

	if !strings.Contains(err.Error(), "list branches fatal") {
		t.Fatalf("wrong error returned: %s", err.Error())
	}

	serviceMock.AssertExpectations(t)
	clientMock.AssertExpectations(t)
}

func TestSyncBackendProjectsTick_Failure(t *testing.T) {
	scheme := runtime.NewScheme()
	utilRuntime.Must(gerritApi.AddToScheme(scheme))
	utilRuntime.Must(coreV1Api.AddToScheme(scheme))

	g := gerritApi.Gerrit{
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "ns", Name: "ger1",
		},
	}

	cl := fake.NewClientBuilder().WithStatusSubresource(&gerritApi.Gerrit{}, &gerritApi.GerritProject{}).WithScheme(scheme).WithRuntimeObjects(&g).Build()
	serviceMock := gmock.Interface{}

	serviceMock.On("GetRestClient", &g).
		Return(nil, errors.New("gerrit client fatal")).Once()

	rcn := Reconcile{
		client:  cl,
		service: &serviceMock,
	}

	err := rcn.syncBackendProjectsTick(context.Background())
	if err == nil {
		t.Fatal("no error returned")
	}

	if !strings.Contains(err.Error(), "gerrit client fatal") {
		t.Fatalf("wrong error returned: %s", err.Error())
	}

	clientMock := gerritClientMocks.ClientInterface{}
	serviceMock.On("GetRestClient", &g).Return(&clientMock, nil)

	clientMock.On("ListProjects", "CODE").
		Return(nil, errors.New("list projects fatal"))

	err = rcn.syncBackendProjectsTick(context.Background())
	if err == nil {
		t.Fatal("no error returned")
	}

	if !strings.Contains(err.Error(), "list projects fatal") {
		t.Fatalf("wrong error returned: %s", err.Error())
	}

	serviceMock.AssertExpectations(t)
	clientMock.AssertExpectations(t)
}

func TestSyncBackendProjects(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))

	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, ctrl.Options{
		Scheme:     scheme,
		Metrics:    metricsserver.Options{BindAddress: "0"},
		Controller: config.Controller{SkipNameValidation: helper.NewTrue()},
	})
	require.NoError(t, err)

	serviceMock := &gmock.Interface{}
	serviceMock.On("GetRestClient", mock.Anything).Return(nil, errors.New("gerrit client fatal"))

	// The mock logger of edp-common has no lock.
	logged := make(chan string, 1)
	logger := funcr.New(func(_, args string) {
		select {
		case logged <- args:
		default:
		}
	}, funcr.Options{})

	rcn := Reconcile{
		client:  fake.NewClientBuilder().WithScheme(scheme).WithObjects(testGerrit()).Build(),
		service: serviceMock,
		log:     logger,
	}

	recorder := &runnableRecorder{Manager: mgr}
	require.NoError(t, rcn.SetupWithManager(recorder, time.Millisecond))
	require.Len(t, recorder.funcs, 1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stopped := make(chan error, 1)

	go func() { stopped <- recorder.funcs[0].Start(ctx) }()

	select {
	case got := <-logged:
		assert.Contains(t, got, "gerrit client fatal")
	case <-time.After(syncTestTimeout):
		require.Fail(t, "the sync logs no error")
	}

	cancel()

	select {
	case err := <-stopped:
		assert.NoError(t, err)
	case <-time.After(syncTestTimeout):
		require.Fail(t, "the sync does not stop with its context")
	}
}
