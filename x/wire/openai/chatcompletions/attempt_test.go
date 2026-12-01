package chatcompletions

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
	start := `data: {"object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":50,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":30,"cache_write_tokens":5}}}` + "\n\n" +
		`data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"completion_tokens":4,"completion_tokens_details":{"reasoning_tokens":0}}}` + "\n\n"
	complete := start + "data: [DONE]\n\n"
	failed := start + `data: {"error":{"message":"test stream failure"}}` + "\n\n"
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
