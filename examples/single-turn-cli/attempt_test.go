package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewhowdencom/ore/agent"
	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/cognitive"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/loop"
	"github.com/andrewhowdencom/ore/models"
	"github.com/andrewhowdencom/ore/provider"
	"github.com/andrewhowdencom/ore/x/provider/openai"
	"github.com/andrewhowdencom/ore/x/provider/retry"
	"github.com/stretchr/testify/require"
)

func TestStandaloneAgentObservesRetryAttempts(t *testing.T) {
	for _, tt := range []struct {
		name                                        string
		firstUnavailable, cancelBackoff, failStream bool
		outcomes                                    []provider.AttemptOutcome
	}{
		{name: "retry before output", firstUnavailable: true, outcomes: []provider.AttemptOutcome{provider.AttemptFailed, provider.AttemptSucceeded}},
		{name: "cancel before retry", firstUnavailable: true, cancelBackoff: true, outcomes: []provider.AttemptOutcome{provider.AttemptFailed}},
		{name: "no retry after output", failStream: true, outcomes: []provider.AttemptOutcome{provider.AttemptFailed}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(loop.WithThreadID(t.Context(), "support-ticket"), 5*time.Second)
			defer cancel()
			var requests atomic.Int32
			streamed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if n := requests.Add(1); tt.firstUnavailable && n == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, `{"error":{"type":"server_error","message":"busy"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hello"}}]}`+"\n\n")
				if err := http.NewResponseController(w).Flush(); err != nil {
					return
				}
				select {
				case <-streamed:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, `data: {"object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":0}}}`+"\n\n")
				if tt.failStream {
					_, _ = io.WriteString(w, `data: {"error":{"message":"stream aborted"}}`+"\n\n")
				} else {
					_, _ = io.WriteString(w, "data: [DONE]\n\n")
				}
			}))
			defer server.Close()

			var attempts []provider.Attempt
			p, err := openai.New(openai.WithAPIKey("test"), openai.WithBaseURL(server.URL), openai.WithAttemptObserver(func(ctx context.Context, a provider.Attempt) {
				id, ok := loop.ThreadIDFrom(ctx)
				if !ok || id != "support-ticket" {
					t.Errorf("unexpected caller thread: %q", id)
				}
				attempts = append(attempts, a)
			}))
			require.NoError(t, err)
			opts := []retry.Option{retry.WithMaxAttempts(2), retry.WithBaseDelay(time.Nanosecond)}
			switch {
			case tt.cancelBackoff:
				opts = append(opts, retry.WithClassifier(func(error) (retry.Action, time.Duration) {
					cancel()
					return retry.ActionRetry, time.Hour
				}))
			case tt.failStream:
				// Force a retry verdict if the streaming backstop ever stops working.
				opts = append(opts, retry.WithClassifier(func(error) (retry.Action, time.Duration) {
					return retry.ActionRetry, 0
				}))
			}
			var once sync.Once
			var deltas []string
			step := loop.New(loop.WithOnEmit(func(_ context.Context, ev loop.OutputEvent) {
				if event, ok := ev.(loop.ArtifactEvent); ok {
					if text, ok := event.Artifact.(artifact.TextDelta); ok {
						deltas = append(deltas, text.Content)
						once.Do(func() { close(streamed) })
					}
				}
			}))
			t.Cleanup(func() { _ = step.Close() })
			support := agent.New("support",
				agent.WithPattern(&cognitive.SingleShot{}), agent.WithStep(step),
				agent.WithProvider(retry.New(p, opts...)), agent.WithSpec(models.Spec{Name: "test-model"}),
			)
			t.Cleanup(func() { _ = support.Close() })
			state := ledger.NewThread()
			state.Append(ledger.RoleUser, artifact.Text{Content: "Does this support retries?"})
			_, err = support.Run(ctx, state)
			switch {
			case tt.cancelBackoff:
				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, deltas)
			case tt.failStream:
				require.ErrorContains(t, err, "stream aborted")
				require.Equal(t, []string{"hello"}, deltas)
			default:
				require.NoError(t, err)
				require.Equal(t, []string{"hello"}, deltas)
			}
			require.Len(t, state.Turns(), 1, "attempt accounting doesn't require a saved turn")
			require.EqualValues(t, len(tt.outcomes), requests.Load())
			require.Len(t, attempts, len(tt.outcomes))
			ids := make(map[string]bool)
			for i, a := range attempts {
				require.NotEmpty(t, a.ID)
				require.False(t, ids[a.ID])
				ids[a.ID] = true
				require.Equal(t, "openai", a.Service)
				require.Equal(t, "test-model", a.Model)
				require.Equal(t, tt.outcomes[i], a.Outcome)
				if i == 0 && tt.firstUnavailable {
					require.Equal(t, artifact.Usage{}, a.Usage)
				} else {
					require.Equal(t, artifact.Usage{InputTokens: new(12), OutputTokens: new(4), CacheReadInputTokens: new(0)}, a.Usage)
				}
			}
		})
	}
}
