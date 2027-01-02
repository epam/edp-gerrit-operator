package k8s

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/remotecommand"
	coreV1Client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdApi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"
)

type podCommandResult struct {
	stdout, stderr string
	status         metav1.Status
}

// serve answers an exec request with the streams stdout, stderr and error.
func (c podCommandResult) serve(w http.ResponseWriter, r *http.Request) error {
	status, err := json.Marshal(c.status)
	if err != nil {
		return err
	}

	// The client closes the connection at the end of all streams, and the write of an empty last frame can then
	// fail. The error stream is last: its status is never empty.
	outputs := []struct {
		streamType string
		data       []byte
	}{
		{coreV1Api.StreamTypeStdout, []byte(c.stdout)},
		{coreV1Api.StreamTypeStderr, []byte(c.stderr)},
		{coreV1Api.StreamTypeError, status},
	}

	if _, err = httpstream.Handshake(r, w, []string{remotecommand.StreamProtocolV4Name}); err != nil {
		return err
	}

	streams := make(chan httpstream.Stream, len(outputs))

	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, _ <-chan struct{}) error {
		streams <- stream

		return nil
	})
	if conn == nil {
		return errors.New("failed to upgrade the connection")
	}

	defer func() { _ = conn.Close() }()

	opened := make(map[string]httpstream.Stream, len(outputs))

	for range outputs {
		select {
		case stream := <-streams:
			opened[stream.Headers().Get(coreV1Api.StreamType)] = stream
		case <-conn.CloseChan():
			return errors.New("the connection closed before all streams were open")
		}
	}

	for _, output := range outputs {
		stream, ok := opened[output.streamType].(interface {
			WriteData(data []byte, fin bool) error
		})
		if !ok {
			return fmt.Errorf("no writable stream %q", output.streamType)
		}

		if err = stream.WriteData(output.data, true); err != nil {
			return fmt.Errorf("failed to write stream %q: %w", output.streamType, err)
		}
	}

	<-conn.CloseChan()

	return nil
}

// newExecService returns a service for an API server with one pod that gives result for each command.
func newExecService(t *testing.T, result podCommandResult) *K8SService {
	t.Helper()

	return newExecServiceWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, result.serve(w, r))
	})
}

func newExecServiceWithHandler(t *testing.T, execHandler http.HandlerFunc) *K8SService {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/namespaces/ns/pods/gerrit", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		assert.NoError(t, json.NewEncoder(w).Encode(coreV1Api.Pod{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "gerrit"},
			Spec:       coreV1Api.PodSpec{Containers: []coreV1Api.Container{{Name: "gerrit"}}},
		}))
	})

	var execHandlers sync.WaitGroup

	mux.HandleFunc("POST /api/v1/namespaces/ns/pods/gerrit/exec", func(w http.ResponseWriter, r *http.Request) {
		execHandlers.Add(1)
		defer execHandlers.Done()

		execHandler(w, r)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(func() {
		server.Close()
		// Close does not wait for the handler of an upgraded connection.
		execHandlers.Wait()
	})

	kubeconfig := filepath.Join(t.TempDir(), "config")
	require.NoError(t, clientcmd.WriteToFile(clientcmdApi.Config{
		Clusters:       map[string]*clientcmdApi.Cluster{"test": {Server: server.URL}},
		Contexts:       map[string]*clientcmdApi.Context{"test": {Cluster: "test"}},
		CurrentContext: "test",
	}, kubeconfig))
	t.Setenv("KUBECONFIG", kubeconfig)

	coreClient, err := coreV1Client.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)

	return &K8SService{CoreClient: coreClient}
}

func exitStatus(code string) metav1.Status {
	return metav1.Status{
		Status: metav1.StatusFailure,
		Reason: remotecommand.NonZeroExitCodeReason,
		Details: &metav1.StatusDetails{
			Causes: []metav1.StatusCause{{Type: remotecommand.ExitCodeCauseType, Message: code}},
		},
	}
}

func TestK8SService_ExecInPod(t *testing.T) {
	svc := newExecService(t, podCommandResult{
		stdout: "out",
		stderr: "warning",
		status: metav1.Status{Status: metav1.StatusSuccess},
	})

	stdout, stderr, err := svc.ExecInPod("ns", "gerrit", []string{"true"})
	require.NoError(t, err)

	out, err := io.ReadAll(stdout)
	require.NoError(t, err)
	assert.Equal(t, "out", string(out))

	errOut, err := io.ReadAll(stderr)
	require.NoError(t, err)
	assert.Equal(t, "warning", string(errOut))
}

func TestK8SService_ExecInPod_Error(t *testing.T) {
	tests := []struct {
		name    string
		stderr  string
		wantErr string
	}{
		{
			name:    "with error output",
			stderr:  "chown: /data/file: No such file or directory\n",
			wantErr: "command terminated with exit code 17: chown: /data/file: No such file or directory",
		},
		{
			name:    "without error output",
			wantErr: "command terminated with exit code 17",
		},
		{
			name:    "long error output keeps its end",
			stderr:  strings.Repeat("x", 100_000) + "fatal: last line",
			wantErr: "x" + "fatal: last line",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newExecService(t, podCommandResult{stderr: tt.stderr, status: exitStatus("17")})

			_, _, err := svc.ExecInPod("ns", "gerrit", []string{"false"})
			require.Error(t, err)

			assert.True(t, strings.HasSuffix(err.Error(), tt.wantErr), err.Error())
			assert.Less(t, len(err.Error()), 10_000)

			var exitErr exec.ExitError
			require.ErrorAs(t, err, &exitErr)
			assert.Equal(t, 17, exitErr.ExitStatus())
		})
	}
}

func TestK8SService_ExecInPod_ConnectionError(t *testing.T) {
	svc := newExecServiceWithHandler(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })

	_, _, err := svc.ExecInPod("ns", "gerrit", []string{"/bin/sh", "-c", "echo script"})
	require.ErrorContains(t, err, "pods/gerrit/exec")
	assert.ErrorContains(t, err, "EOF")
	assert.NotContains(t, err.Error(), "script")
}
