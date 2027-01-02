package git

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClient_EmptyAnswer(t *testing.T) {
	server, _ := newRefOrigin(t)
	cl := New(server.URL+"/a", t.TempDir(), "admin", "secret")
	commitToRef(t, cl)

	var status int

	backend := server.Config.Handler
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			backend.ServeHTTP(w, r)
			return
		}

		w.WriteHeader(status)
	})

	const wantErr = "unable to read the answer of the server: reader is empty"

	for _, status = range []int{http.StatusOK, http.StatusNoContent} {
		_, err := cl.Push(refProject, "origin", "HEAD:"+configRef)
		require.ErrorContains(t, err, "unable to push HEAD:refs/meta/config: ")
		require.ErrorContains(t, err, wantErr)
	}

	_, err := cl.CloneRef(refProject, configRef)
	require.ErrorContains(t, err, "unable to fetch refs/meta/config: ")
	require.ErrorContains(t, err, wantErr)
}
