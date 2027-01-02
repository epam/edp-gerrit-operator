package git

import (
	"net/http"

	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/utils/ioutil"
	"github.com/pkg/errors"
)

func init() {
	transport := githttp.NewClient(&http.Client{Transport: answerChecker{http.DefaultTransport}})

	client.InstallProtocol("http", transport)
	client.InstallProtocol("https", transport)
}

// answerChecker is necessary because go-git reports an empty answer to a push as a success.
// The TLS and proxy options of go-git do not work with it: they need an *http.Transport.
type answerChecker struct {
	http.RoundTripper
}

func (c answerChecker) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := c.RoundTripper.RoundTrip(request)
	if err != nil || request.Method != http.MethodPost || response.StatusCode/100 != 2 {
		return response, err
	}

	body, err := ioutil.NonEmptyReader(response.Body)
	if err != nil {
		_ = response.Body.Close()

		return nil, errors.Wrap(err, "unable to read the answer of the server")
	}

	response.Body = ioutil.NewReadCloser(body, response.Body)

	return response, nil
}
