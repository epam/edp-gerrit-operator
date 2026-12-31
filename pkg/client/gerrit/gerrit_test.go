package gerrit

import (
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"gopkg.in/resty.v1"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
)

func CreateMockResty() *resty.Client {
	restyClient := resty.New()

	httpmock.DeactivateAndReset()
	httpmock.ActivateNonDefault(restyClient.GetClient())

	return restyClient
}

func TestClient_InitNewRestClient(t *testing.T) {
	cl := Client{}

	err := cl.InitNewRestClient(&gerritApi.Gerrit{}, "", "", "")
	assert.NoError(t, err)
}

func TestClient_CheckCredentials(t *testing.T) {
	restyClient := CreateMockResty()

	cl := Client{
		resty: restyClient,
	}

	httpmock.RegisterResponder("GET", "//%2Fconfig%2Fserver%2Fsummary/config/server/summary", httpmock.NewStringResponder(200, ""))

	credentials, err := cl.CheckCredentials()
	assert.Equal(t, 200, credentials)
	assert.NoError(t, err)
}

func TestClient_GetUser(t *testing.T) {
	restyClient := CreateMockResty()

	cl := Client{
		resty: restyClient,
	}

	user := "test"
	httpmock.RegisterResponder("GET", "//%2Faccounts%2F"+user+"/accounts/"+user,
		httpmock.NewStringResponder(200, ""))

	status, err := cl.GetUser(user)
	assert.Equal(t, 200, *status)
	assert.NoError(t, err)
}

func TestClient_GetUserErr(t *testing.T) {
	restyClient := CreateMockResty()
	cl := Client{
		resty: restyClient,
	}
	user := "test"
	_, err := cl.GetUser(user)
	assert.Error(t, err)
}

func TestNewClient(t *testing.T) {
	cl := NewClient(nil, resty.New())

	accept, ok := cl.resty.Header[acceptHeader]
	if !ok || len(accept) == 0 {
		t.Fatal("no acceptHeader header set")
	}

	assert.Equal(t, accept[0], "application/json")
}
