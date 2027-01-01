package gerrit

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	mock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
)

func TestComponentService_GetGitClient(t *testing.T) {
	secretErr, endpointErr := errors.New("secret fatal"), errors.New("endpoint fatal")

	tests := []struct {
		name         string
		restAPIURL   string
		secretErr    error
		wantBaseURL  string
		wantErr      error
		wantErrorMsg string
	}{
		{name: "REST address of the Gerrit resource", restAPIURL: "https://gerrit.example.com/a/", wantBaseURL: "https://gerrit.example.com/a"},
		{name: "password Secret is not read", secretErr: secretErr, wantErr: secretErr, wantErrorMsg: "Failed to get Gerrit admin password from secret for ns/gerrit"},
		{name: "external endpoint is not read", wantErr: endpointErr, wantErrorMsg: "Failed to get Gerrit REST API URL ns/gerrit"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			platform := mock.NewPlatformService(t)
			platform.On("GetSecretData", "ns", "gerrit-admin-password").
				Return(map[string][]byte{"password": []byte("secret")}, tt.secretErr)

			if errors.Is(tt.wantErr, endpointErr) {
				platform.On("GetExternalEndpoint", "ns", "gerrit").Return("", "", endpointErr)
			}

			s := ComponentService{PlatformService: platform, runningInClusterFunc: func() bool { return false }}
			instance := &gerritApi.Gerrit{
				ObjectMeta: metaV1.ObjectMeta{Name: "gerrit", Namespace: "ns"},
				Spec:       gerritApi.GerritSpec{RestAPIUrl: tt.restAPIURL},
			}

			cl, err := s.GetGitClient(instance, t.TempDir())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.ErrorContains(t, err, tt.wantErrorMsg)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantBaseURL, cl.GerritBaseURL())
		})
	}
}
