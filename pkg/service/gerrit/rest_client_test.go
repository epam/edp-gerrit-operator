package gerrit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/resty.v1"

	pmock "github.com/epam/edp-gerrit-operator/v2/mock/platform"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
)

// Each controller has its own ComponentService. A new admin password must reach all of them.
func TestComponentService_GetRestClient_PasswordChange(t *testing.T) {
	var passwords []string

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, sent, _ := r.BasicAuth()
		passwords = append(passwords, sent)
	}))
	t.Cleanup(server.Close)

	instance := CreateGerritInstance()
	instance.Spec.RestAPIUrl = server.URL + "/a/"
	secretName := fmt.Sprintf("%v-admin-password", instance.Name)

	ps := &pmock.PlatformService{}
	ps.On("GetSecretData", instance.Namespace, secretName).
		Return(map[string][]byte{password: []byte("first-value")}, nil).Once()
	ps.On("GetSecretData", instance.Namespace, secretName).
		Return(map[string][]byte{password: []byte("second-value")}, nil).Once()
	ps.On("GetSecretData", mock.Anything, mock.Anything).Return(nil, assert.AnError)

	svc := ComponentService{PlatformService: ps, gerritClient: &gerritClient.Client{}}
	defaultUser := resty.DefaultClient.UserInfo

	first, err := svc.GetRestClient(instance)
	require.NoError(t, err)

	second, err := svc.GetRestClient(instance)
	require.NoError(t, err)

	for _, cl := range []gerritClient.ClientInterface{second, first} {
		_, err = cl.CheckCredentials()
		require.NoError(t, err)
	}

	assert.Equal(t, []string{"second-value", "first-value"}, passwords)
	assert.Equal(t, defaultUser, resty.DefaultClient.UserInfo)

	_, err = svc.GetRestClient(instance)
	require.ErrorIs(t, err, assert.AnError)
}
