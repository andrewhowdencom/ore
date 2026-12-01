package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/models"
	"github.com/andrewhowdencom/ore/provider"
	"github.com/stretchr/testify/require"
)

func TestObserveAttempt(t *testing.T) {
	start := sseEvent("message_start", `{"type":"message_start","message":{"id":"msg","type":"message","content":[],"role":"assistant","usage":{"input_tokens":15,"output_tokens":1,"cache_read_input_tokens":30,"cache_creation_input_tokens":5}}}`) +
		sseEvent("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4,"output_tokens_details":{"thinking_tokens":0}}}`)
	complete := start + sseEvent("message_stop", `{"type":"message_stop"}`)
	failed := start + sseEvent("error", `{"type":"error","error":{"type":"overloaded_error","message":"test stream failure"}}`)
	usage := artifact.Usage{
		InputTokens: new(50), OutputTokens: new(4), CacheReadInputTokens: new(30),
		CacheWriteInputTokens: new(5), ReasoningOutputTokens: new(0),
	}
	stop := artifact.StopReason{Reason: artifact.StopReasonStop}
	for _, tt := range []struct {
		name, body    string
		outcome       provider.AttemptOutcome
		wantArtifacts []artifact.Artifact
	}{
		{"success", complete, provider.AttemptSucceeded, []artifact.Artifact{stop, usage}},
		{"reported failure", failed, provider.AttemptFailed, nil},
		{"canceled send", complete, provider.AttemptCanceled, []artifact.Artifact{stop}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Model string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "resolved-model" {
					http.Error(w, "unexpected request model", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			type observation struct {
				ctx     context.Context
				attempt provider.Attempt
			}
			var observed []observation
			p, err := New(WithBaseURL(server.URL), WithAPIKey("test"),
				WithNameResolver(func(string) string { return "resolved-model" }),
				WithAttemptObserver("test-service", func(ctx context.Context, a provider.Attempt) {
					observed = append(observed, observation{ctx, a})
				}),
			)
			require.NoError(t, err)
			spec := models.Spec{Name: "canonical"}
			var artifacts []artifact.Artifact
			if tt.outcome == provider.AttemptCanceled {
				ch := make(chan artifact.Artifact)
				done := make(chan error, 1)
				go func() { done <- p.Invoke(ctx, ledger.NewThread(), spec, ch) }()
				select {
				case a := <-ch:
					artifacts = append(artifacts, a)
					// Usage has been decoded. With no receiver for the next artifact,
					// the only way out of that send is cancellation.
					cancel()
				case err := <-done:
					t.Fatalf("invoke returned before the stop reason: %v", err)
				case <-ctx.Done():
					t.Fatal("timed out waiting for the stop reason")
				}
				err = <-done
				require.ErrorIs(t, err, context.Canceled)
			} else {
				ch := make(chan artifact.Artifact, 8)
				err = p.Invoke(ctx, ledger.NewThread(), spec, ch)
				close(ch)
				for a := range ch {
					artifacts = append(artifacts, a)
				}
				if tt.outcome == provider.AttemptFailed {
					require.ErrorContains(t, err, "test stream failure")
				} else {
					require.NoError(t, err)
				}
			}
			require.Equal(t, tt.wantArtifacts, artifacts)
			require.Len(t, observed, 1)
			require.Same(t, ctx, observed[0].ctx)
			got := observed[0].attempt
			require.NotEmpty(t, got.ID)
			require.Equal(t, "test-service", got.Service)
			require.Equal(t, "resolved-model", got.Model)
			require.Equal(t, tt.outcome, got.Outcome)
			require.Equal(t, usage, got.Usage)
		})
	}
}

func TestObserveLocalFailure(t *testing.T) {
	var observed []provider.Attempt
	p, err := New(WithAPIKey("test"), WithAttemptObserver("test-service", func(_ context.Context, a provider.Attempt) {
		observed = append(observed, a)
	}))
	require.NoError(t, err)
	ch := make(chan artifact.Artifact, 1)
	err = p.Invoke(t.Context(), ledger.NewThread(), models.Spec{}, ch)
	require.ErrorContains(t, err, "spec.Name")
	require.Empty(t, ch)
	require.Len(t, observed, 1)
	require.NotEmpty(t, observed[0].ID)
	require.Empty(t, observed[0].Model)
	require.Equal(t, provider.AttemptFailed, observed[0].Outcome)
	require.Equal(t, artifact.Usage{}, observed[0].Usage)
}
