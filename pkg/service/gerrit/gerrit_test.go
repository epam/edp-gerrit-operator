package gerrit

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"
	appsv1 "k8s.io/api/apps/v1"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	name      = "name"
	namespace = "namespace"
	key       = "key"
	value     = "value"
	oldK      = "old key"
	oldV      = "old value"
	sc        = "sc"
	h         = "h"
)

func CreateGerritInstance() *gerritApi.Gerrit {
	return &gerritApi.Gerrit{
		ObjectMeta: metaV1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
	}
}

func TestErrUserNotFoundError(t *testing.T) {
	t.Parallel()

	str := "err not found"
	tnf := UserNotFoundError(str)

	assert.Equal(t, str, tnf.Error())
}

func TestIsErrUserNotFound(t *testing.T) {
	t.Parallel()

	t.Run("should return true for UserNotFoundError", func(t *testing.T) {
		t.Parallel()

		tnf := UserNotFoundError("err not found")
		err := errors.Wrap(tnf, "error")

		assert.True(t, IsErrUserNotFound(err), "wrong error type")
	})

	t.Run("should return false for other errors", func(t *testing.T) {
		t.Parallel()

		err := errors.New("random error")
		notExistsErr := os.ErrNotExist

		assert.False(t, IsErrUserNotFound(nil))
		assert.False(t, IsErrUserNotFound(err))
		assert.False(t, IsErrUserNotFound(notExistsErr))
	})
}

func TestComponentService_IsDeploymentReady(t *testing.T) {
	ps := &pmock.PlatformService{}
	CS := ComponentService{
		PlatformService: ps,
	}
	inst := &gerritApi.Gerrit{}

	ps.On("IsDeploymentReady", inst).Return(true, nil)

	ready, err := CS.IsDeploymentReady(inst)
	assert.True(t, ready)
	assert.NoError(t, err)
}

func Test_setAnnotation_EmptyInstance(t *testing.T) {
	inst := &gerritApi.Gerrit{}
	CS := ComponentService{}

	CS.setAnnotation(inst, key, value)

	assert.Equal(t, map[string]string{key: value}, inst.Annotations)
}

func Test_setAnnotation(t *testing.T) {
	inst := &gerritApi.Gerrit{
		ObjectMeta: metaV1.ObjectMeta{
			Annotations: map[string]string{oldK: oldV},
		},
	}
	CS := ComponentService{}

	CS.setAnnotation(inst, key, value)

	assert.Equal(t, map[string]string{key: value, oldK: oldV}, inst.Annotations)
}

func TestComponentService_Configure_CreateSecretErr(t *testing.T) {
	instance := CreateGerritInstance()
	ps := &pmock.PlatformService{}
	kc := fake.NewClientBuilder().Build()
	ks := &runtime.Scheme{}
	CS := ComponentService{PlatformService: ps, client: kc, k8sScheme: ks}
	errTest := errors.New("test")

	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return("", "", nil)
	ps.On("CreateSecret", instance, instance.Name+"-admin-password", mock.Anything, mock.Anything).Return(errTest)

	err := CS.Configure(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), errTest.Error()))
}

func TestComponentService_Configure_GetPodsErr(t *testing.T) {
	instance := CreateGerritInstance()
	ps := &pmock.PlatformService{}
	kc := fake.NewClientBuilder().Build()
	ks := &runtime.Scheme{}
	CS := ComponentService{PlatformService: ps, client: kc, k8sScheme: ks}
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)
	secretData := map[string][]byte{
		"password": {'o'},
	}
	podList := &coreV1Api.PodList{}
	errTest := errors.New("test")

	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return("", "", nil)
	ps.On("CreateSecret", instance, instance.Name+"-admin-password", mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetPods", instance.Namespace, &metaV1.ListOptions{LabelSelector: "app=" + instance.Name}).Return(podList, errTest)

	err := CS.Configure(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), errTest.Error()))
	assert.Contains(t, err.Error(), "unable to determine Gerrit pod name")
}

func TestComponentService_Configure_CheckCredentialsErr(t *testing.T) {
	instance := CreateGerritInstance()
	ps := &pmock.PlatformService{}
	kc := fake.NewClientBuilder().Build()
	ks := &runtime.Scheme{}
	gc := gerrit.NewClient(nil, resty.New())
	CS := ComponentService{PlatformService: ps, client: kc, k8sScheme: ks, gerritClient: &gc}
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)
	secretData := map[string][]byte{
		"password": {'o'},
	}
	podList := &coreV1Api.PodList{
		Items: []coreV1Api.Pod{{
			TypeMeta: metaV1.TypeMeta{},
		}},
	}

	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return("", "", nil)
	ps.On("CreateSecret", instance, instance.Name+"-admin-password", mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetPods", instance.Namespace, &metaV1.ListOptions{LabelSelector: "app=" + instance.Name}).Return(podList, nil)

	err := CS.Configure(context.Background(), instance)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "Unable to verify Gerrit credentials")
}

func TestComponentService_GetRestClient(t *testing.T) {
	instance := CreateGerritInstance()
	secretData := map[string][]byte{
		"password": {'o'},
	}
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)

	ps := &pmock.PlatformService{}
	CS := ComponentService{gerritClient: &gerrit.Client{}, PlatformService: ps}

	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return("", "", nil)

	_, err := CS.GetRestClient(instance)
	assert.NoError(t, err)
}

func TestComponentService_ExposeConfiguration_CreateUserErr(t *testing.T) {
	instance := CreateGerritInstance()
	ciUserSecretName := fmt.Sprintf("%v-%v", instance.Name, spec.GerritDefaultCiUserSecretPostfix)
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)

	secretData := map[string][]byte{
		"password": {'o'},
	}
	scheme := runtime.NewScheme()
	scheme.AddKnownTypes(appsv1.SchemeGroupVersion, &gerritApi.Gerrit{})
	k8sClient := fake.NewClientBuilder().WithStatusSubresource(&gerritApi.Gerrit{}).
		WithScheme(scheme).
		WithObjects().
		Build()

	ps := &pmock.PlatformService{}
	CS := ComponentService{PlatformService: ps, gerritClient: &gerrit.Client{}, client: k8sClient}

	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return(h, sc, nil)
	ps.On("CreateSecret", instance, ciUserSecretName, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", instance.Namespace, ciUserSecretName).Return(secretData, nil)

	_, err := CS.ExposeConfiguration(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "Failed to create ci user"))
}

func TestComponentService_ExposeConfiguration_initRestClientErr(t *testing.T) {
	instance := CreateGerritInstance()
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)
	secretData := map[string][]byte{
		"password": {'o'},
	}
	errTest := errors.New("test")
	ps := &pmock.PlatformService{}
	CS := ComponentService{PlatformService: ps}

	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, errTest)

	_, err := CS.ExposeConfiguration(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "Failed to init Gerrit REST client"))
}

func TestComponentService_ExposeConfiguration_FirstCreateSecretErr(t *testing.T) {
	instance := CreateGerritInstance()
	ciUserSecretName := fmt.Sprintf("%v-%v", instance.Name, spec.GerritDefaultCiUserSecretPostfix)
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)

	secretData := map[string][]byte{
		"password": {'o'},
	}
	errTest := errors.New("test")

	ps := &pmock.PlatformService{}
	CS := ComponentService{PlatformService: ps, gerritClient: &gerrit.Client{}}

	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return(h, sc, nil)
	ps.On("CreateSecret", instance, ciUserSecretName, mock.Anything, mock.Anything).Return(errTest)

	_, err := CS.ExposeConfiguration(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "Failed to create ci user Secret"))
}

func TestComponentService_ExposeConfiguration_GetSecretErr(t *testing.T) {
	instance := CreateGerritInstance()
	ciUserSecretName := fmt.Sprintf("%v-%v", instance.Name, spec.GerritDefaultCiUserSecretPostfix)
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)

	secretData := map[string][]byte{
		"password": {'o'},
	}
	errTest := errors.New("test")

	ps := &pmock.PlatformService{}
	CS := ComponentService{PlatformService: ps, gerritClient: &gerrit.Client{}}

	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return(h, sc, nil)
	ps.On("CreateSecret", instance, ciUserSecretName, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", instance.Namespace, ciUserSecretName).Return(secretData, errTest)

	_, err := CS.ExposeConfiguration(context.Background(), instance)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "Failed to get Secret"))
}

func TestComponentService_Configure_CreateGroups(t *testing.T) {
	kc, instance := storeGerrit(t, CreateGerritInstance())
	gerritClient := gerritClientMocks.ClientInterface{}
	ps := &pmock.PlatformService{}
	ks := &runtime.Scheme{}
	CS := ComponentService{PlatformService: ps, client: kc, k8sScheme: ks, gerritClient: &gerritClient}
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)
	secretData := map[string][]byte{
		"password": {'o'},
	}

	podList := &coreV1Api.PodList{
		Items: []coreV1Api.Pod{{
			TypeMeta: metaV1.TypeMeta{},
		}},
	}

	ps.On("GetExternalEndpoint", instance.Namespace, instance.Name).Return("", "", nil)
	ps.On("CreateSecret", instance, instance.Name+"-admin-password", mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", instance.Namespace, secretName).Return(secretData, nil)
	ps.On("GetPods", instance.Namespace, &metaV1.ListOptions{LabelSelector: "app=" + instance.Name}).Return(podList, nil)
	onPodCommand(ps, findWrongOwner).Return(strings.NewReader(""), nil, nil)

	gerritClient.On("InitNewRestClient", instance, ":///a/", "admin", "o").Return(nil)
	gerritClient.On("CheckCredentials").Return(200, nil)
	gerritClient.On("GroupExists", mock.Anything).Return(false, nil)
	gerritClient.On("CreateGroup", mock.Anything, mock.Anything, mock.Anything).Return(&gerrit.Group{}, nil)
	gerritClient.On("InitAllProjects",
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

	err := CS.Configure(context.Background(), instance)
	assert.NoError(t, err)

	ps.AssertExpectations(t)
	gerritClient.AssertExpectations(t)
}

func TestNewComponentService(t *testing.T) {
	svc := NewComponentService(nil, nil, nil)
	_, ok := svc.(ComponentService)
	assert.True(t, ok)
}

func TestComponentService_GetGerritRestApiUrl(t *testing.T) {
	tests := []struct {
		name       string
		restAPIUrl string
		inCluster  bool
		want       string
	}{
		{name: "in the cluster", inCluster: true, want: "http://g1.ns1:8080/a/"},
		{name: "out of the cluster", want: "https://gerrit.example.com/a/"},
		{name: "address of the spec", restAPIUrl: "https://example.com/a/", want: "https://example.com/a/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := gerritApi.Gerrit{
				ObjectMeta: metaV1.ObjectMeta{Name: "g1", Namespace: "ns1"},
				Spec:       gerritApi.GerritSpec{RestAPIUrl: tt.restAPIUrl},
			}
			ps := &pmock.PlatformService{}
			ps.On("GetExternalEndpoint", g.Namespace, g.Name).Return("gerrit.example.com", "https", nil).Maybe()

			s := ComponentService{PlatformService: ps, runningInClusterFunc: func() bool { return tt.inCluster }}

			url, err := s.getGerritRestApiUrl(&g)
			require.NoError(t, err)
			assert.Equal(t, tt.want, url)
		})
	}
}

func TestComponentService_exposeArgoCDConfiguration(t *testing.T) {
	gerritInstance := &gerritApi.Gerrit{
		TypeMeta: metaV1.TypeMeta{},
		ObjectMeta: metaV1.ObjectMeta{
			Namespace: "test-ns",
			Name:      "test-name",
		},
	}

	tests := []struct {
		name            string
		PlatformService func(t *testing.T) platform.PlatformService
		gerritClient    func(t *testing.T) gerrit.ClientInterface
		gerrit          *gerritApi.Gerrit
		wantErr         require.ErrorAssertionFunc
		errContains     string
	}{
		{
			name: "success expose argocd configuration",
			PlatformService: func(t *testing.T) platform.PlatformService {
				serviceMock := &pmock.PlatformService{}
				serviceMock.On("GetSecretData", "test-ns", "test-name-argocd-password").
					Return(map[string][]byte{password: []byte("stored-value")}, nil)
				serviceMock.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(nil)

				return serviceMock
			},
			gerritClient: func(t *testing.T) gerrit.ClientInterface {
				clientMock := &gerritClientMocks.ClientInterface{}
				clientMock.On("CreateUser", "argocd", "stored-value", mock.Anything).
					Return(nil)
				clientMock.On("AddUserToGroups", mock.Anything, mock.Anything).
					Return(nil)

				return clientMock
			},
			wantErr: require.NoError,
		},
		{
			name: "failed to create user secret",
			PlatformService: func(t *testing.T) platform.PlatformService {
				serviceMock := &pmock.PlatformService{}
				serviceMock.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(errors.New("failed to create secret"))

				return serviceMock
			},
			gerritClient: func(t *testing.T) gerrit.ClientInterface {
				clientMock := &gerritClientMocks.ClientInterface{}

				return clientMock
			},
			wantErr:     require.Error,
			errContains: "failed to create secret",
		},
		{
			name: "failed to create user",
			PlatformService: func(t *testing.T) platform.PlatformService {
				serviceMock := &pmock.PlatformService{}
				serviceMock.On("GetSecretData", "test-ns", "test-name-argocd-password").
					Return(map[string][]byte{password: []byte("stored-value")}, nil)
				serviceMock.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(nil)

				return serviceMock
			},
			gerritClient: func(t *testing.T) gerrit.ClientInterface {
				clientMock := &gerritClientMocks.ClientInterface{}
				clientMock.On("CreateUser", mock.Anything, mock.Anything, mock.Anything).
					Return(errors.New("failed to create user"))

				return clientMock
			},
			wantErr:     require.Error,
			errContains: "failed to create user",
		},
		{
			name: "failed to add user to groups",
			PlatformService: func(t *testing.T) platform.PlatformService {
				serviceMock := &pmock.PlatformService{}
				serviceMock.On("GetSecretData", "test-ns", "test-name-argocd-password").
					Return(map[string][]byte{password: []byte("stored-value")}, nil)
				serviceMock.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(nil)

				return serviceMock
			},
			gerritClient: func(t *testing.T) gerrit.ClientInterface {
				clientMock := &gerritClientMocks.ClientInterface{}
				clientMock.On("CreateUser", mock.Anything, mock.Anything, mock.Anything).
					Return(nil)
				clientMock.On("AddUserToGroups", mock.Anything, mock.Anything).
					Return(errors.New("failed to add user to groups"))

				return clientMock
			},
			wantErr:     require.Error,
			errContains: "failed to add user to groups",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &ComponentService{
				PlatformService: tt.PlatformService(t),
				gerritClient:    tt.gerritClient(t),
			}

			err := s.exposeArgoCDConfiguration(context.Background(), gerritInstance)

			tt.wantErr(t, err)

			if tt.errContains != "" {
				assert.Contains(t, err.Error(), tt.errContains)
			}
		})
	}
}
