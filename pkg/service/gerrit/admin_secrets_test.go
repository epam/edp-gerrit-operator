package gerrit

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sTesting "k8s.io/client-go/testing"

	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const (
	testStoredPassword = "stored-value"

	adminPasswordSecret = "name-admin-password"
	adminTokenSecret    = "name-admin-token"
)

func assertHashOf(t *testing.T, adminPassword, stored string) {
	t.Helper()

	salt, want := parseGerritHash(t, stored)

	hash, err := bcryptHash([]byte(adminPassword+"\x00"), salt)
	require.NoError(t, err)
	assert.Equal(t, want, hash)
}

func TestComponentService_CreateAdminSecrets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		stored       []*coreV1Api.Secret
		wantPassword string
		wantHash     string
	}{
		{name: "new install"},
		{
			name:         "only the password is stored",
			stored:       []*coreV1Api.Secret{newSecret(adminPasswordSecret, map[string][]byte{password: []byte(testStoredPassword)})},
			wantPassword: testStoredPassword,
		},
		{
			name: "both are stored",
			stored: []*coreV1Api.Secret{
				newSecret(adminPasswordSecret, map[string][]byte{password: []byte(testStoredPassword)}),
				newSecret(adminTokenSecret, map[string][]byte{"hash": []byte("stored-hash")}),
			},
			wantPassword: testStoredPassword,
			wantHash:     "stored-hash",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ps, clientset, _ := newSecretStore(t, tt.stored...)
			svc := ComponentService{PlatformService: ps}

			var first map[string]map[string][]byte

			for range 2 {
				require.NoError(t, svc.CreateAdminSecrets(CreateGerritInstance()))

				secrets := storedSecrets(t, clientset)
				require.Len(t, secrets, 2)

				if first == nil {
					first = secrets
				}

				assert.Equal(t, first, secrets, "a stored Secret does not change")
			}

			adminPassword, hash := string(first[adminPasswordSecret][password]), string(first[adminTokenSecret]["hash"])

			if tt.wantPassword != "" {
				assert.Equal(t, tt.wantPassword, adminPassword)
			} else {
				assert.Len(t, adminPassword, 16)
				assert.Equal(t, "admin", string(first[adminPasswordSecret][user]))
			}

			if tt.wantHash != "" {
				assert.Equal(t, tt.wantHash, hash)
			} else {
				assert.Len(t, first[adminTokenSecret], 1)
				assertHashOf(t, adminPassword, hash)
			}
		})
	}
}

func TestComponentService_CreateAdminSecrets_Error(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		stored  map[string][]byte
		failed  string
		wantErr string
	}{
		{name: "password is not stored", failed: adminPasswordSecret, wantErr: "failed to create admin Secret"},
		{name: "hash is not stored", failed: adminTokenSecret, wantErr: "failed to create Secret name-admin-token"},
		{
			name:    "password has another key",
			stored:  map[string][]byte{"other-key": []byte(testStoredPassword)},
			wantErr: "the key password of Secret name-admin-password is empty",
		},
		{
			name:    "password is too long",
			stored:  map[string][]byte{password: []byte(strings.Repeat(testStoredPassword, 6))},
			wantErr: "the key password of Secret name-admin-password has more than 71 bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stored []*coreV1Api.Secret
			if tt.stored != nil {
				stored = append(stored, newSecret(adminPasswordSecret, tt.stored))
			}

			ps, clientset, _ := newSecretStore(t, stored...)

			var values []string

			clientset.PrependReactor("create", "secrets", func(action k8sTesting.Action) (bool, runtime.Object, error) {
				secret := action.(k8sTesting.CreateAction).GetObject().(*coreV1Api.Secret)
				values = append(values, string(secret.Data[password])+string(secret.Data["hash"]))

				return secret.Name == tt.failed, nil, assert.AnError
			})

			err := ComponentService{PlatformService: ps}.CreateAdminSecrets(CreateGerritInstance())
			require.ErrorContains(t, err, tt.wantErr)

			for _, value := range append(values, testStoredPassword) {
				assert.NotContains(t, err.Error(), value)
			}

			_, err = clientset.CoreV1().Secrets(namespace).Get(context.Background(), adminTokenSecret, metaV1.GetOptions{})
			assert.Error(t, err)
		})
	}
}

func TestComponentService_CreateAdminSecrets_ReadError(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	ps.On("CreateSecret", mock.Anything, adminPasswordSecret, mock.Anything, mock.Anything).Return(nil)
	ps.On("GetSecretData", namespace, adminPasswordSecret).Return(nil, assert.AnError)

	err := ComponentService{PlatformService: ps}.CreateAdminSecrets(CreateGerritInstance())
	require.ErrorIs(t, err, assert.AnError)
}

func TestComponentService_Configure_RefusedLogin(t *testing.T) {
	t.Parallel()

	ps := &pmock.PlatformService{}
	gc := &gerritClientMocks.ClientInterface{}
	gc.On("CheckCredentials").Return(http.StatusUnauthorized, nil)
	expectConfigure(ps, gc)

	err := ComponentService{PlatformService: ps, gerritClient: gc}.Configure(context.Background(), configuredGerrit())
	require.EqualError(t, err, "login of admin refused by Gerrit: the password in Secret name-admin-password does not "+
		"match Gerrit, or Gerrit has no account admin: only the chart makes the account, at the start of its Gerrit pod")

	gc.AssertNotCalled(t, "GroupExists", mock.Anything)
	gc.AssertNotCalled(t, "HasAllProjectsSetup")
}
