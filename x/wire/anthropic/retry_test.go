package anthropic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/models"
	"github.com/andrewhowdencom/ore/x/provider/retry"
	"github.com/stretchr/testify/require"
)

func TestInvokeDoesNotRetryHTTPError(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	}))
	defer server.Close()
	p, err := New(WithAPIKey("test"), WithBaseURL(server.URL))
	require.NoError(t, err)
	err = p.Invoke(t.Context(), ledger.NewThread(), models.Spec{Name: "claude-test"}, make(chan artifact.Artifact, 1))
	var httpErr retry.HTTPError
	require.ErrorAs(t, err, &httpErr)
	require.Equal(t, http.StatusServiceUnavailable, httpErr.StatusCode())
	require.Equal(t, "1", httpErr.Header().Get("Retry-After"))
	require.EqualValues(t, 1, requests.Load())
}
