package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	networkingV1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	fakeClient "k8s.io/client-go/kubernetes/fake"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	k8sTesting "k8s.io/client-go/testing"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
)

func TestK8SService_GetExternalEndpoint(t *testing.T) {
	t.Parallel()

	type args struct {
		namespace string
		name      string
	}

	type want struct {
		host   string
		scheme string
		err    require.ErrorAssertionFunc
	}

	tests := []struct {
		name    string
		ingress *networkingV1.Ingress
		args    args
		want    want
	}{
		{
			name: "should return external endpoint",
			ingress: &networkingV1.Ingress{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test",
					Namespace: "test",
				},
				Spec: networkingV1.IngressSpec{
					Rules: []networkingV1.IngressRule{
						{
							Host: "test.com",
						},
					},
				},
			},
			args: args{
				namespace: "test",
				name:      "test",
			},
			want: want{
				host:   "test.com",
				scheme: "https",
				err:    require.NoError,
			},
		},
		{
			name:    "should return error if ingress not found",
			ingress: &networkingV1.Ingress{},
			args: args{
				namespace: "test",
				name:      "test",
			},
			want: want{
				host:   "",
				scheme: "",
				err: func(t require.TestingT, err error, _ ...interface{}) {
					require.Error(t, err)
					require.Contains(t, err.Error(), "ingress test in namespace test not found")
				},
			},
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			service := &K8SService{
				networkingClient: fakeClient.NewSimpleClientset(tt.ingress).
					NetworkingV1(),
			}

			gotHost, gotScheme, err := service.GetExternalEndpoint(tt.args.namespace, tt.args.name)
			tt.want.err(t, err)

			assert.Equal(t, tt.want.host, gotHost)
			assert.Equal(t, tt.want.scheme, gotScheme)
		})
	}
}

func TestK8SService_CreateSecret(t *testing.T) {
	t.Parallel()

	type args struct {
		gerrit     *gerritApi.Gerrit
		secretName string
		data       map[string][]byte
		labels     map[string]string
	}

	tests := []struct {
		name       string
		coreClient func(t *testing.T) corev1.CoreV1Interface
		args       args
		wantErr    require.ErrorAssertionFunc
	}{
		{
			name: "should create secret",
			coreClient: func(t *testing.T) corev1.CoreV1Interface {
				return fakeClient.NewSimpleClientset().
					CoreV1()
			},
			args: args{
				gerrit: &gerritApi.Gerrit{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test",
						Namespace: "default",
						UID:       "gerrit-uid",
					},
				},
				secretName: "test-secret",
				data:       map[string][]byte{"test-secret": []byte("test")},
				labels:     map[string]string{"test-label": "test-label-value"},
			},
			wantErr: require.NoError,
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			scheme := runtime.NewScheme()
			require.NoError(t, gerritApi.AddToScheme(scheme))

			s := &K8SService{
				CoreClient: tt.coreClient(t),
				Scheme:     scheme,
			}
			tt.wantErr(t, s.CreateSecret(tt.args.gerrit, tt.args.secretName, tt.args.data, tt.args.labels))

			secret, err := s.CoreClient.Secrets(tt.args.gerrit.Namespace).
				Get(context.Background(), tt.args.secretName, metav1.GetOptions{})
			require.NoError(t, err)
			assert.True(t, metav1.IsControlledBy(secret, tt.args.gerrit))
		})
	}
}

func TestK8SService_GetSecretData(t *testing.T) {
	t.Parallel()

	clientset := fakeClient.NewSimpleClientset(&coreV1Api.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "present", Namespace: "default"},
		Data:       map[string][]byte{"key": []byte("value")},
	})
	clientset.PrependReactor("get", "secrets", func(action k8sTesting.Action) (bool, runtime.Object, error) {
		return action.(k8sTesting.GetAction).GetName() == "refused", nil, assert.AnError
	})

	s := &K8SService{CoreClient: clientset.CoreV1()}

	data, err := s.GetSecretData("default", "present")
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"key": []byte("value")}, data)

	data, err = s.GetSecretData("default", "absent")
	require.NoError(t, err)
	assert.Nil(t, data)

	_, err = s.GetSecretData("default", "refused")
	require.ErrorIs(t, err, assert.AnError)
}
