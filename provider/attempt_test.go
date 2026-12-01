package provider

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/andrewhowdencom/ore/artifact"
)

func TestAttemptObserver(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	seen := map[string]bool{}
	for _, tt := range []struct {
		name string
		err  error
		want AttemptOutcome
	}{
		{"success with canceled context", nil, AttemptSucceeded},
		{"failure with canceled context", errors.New("bad response"), AttemptFailed},
		{"wrapped cancellation", fmt.Errorf("send: %w", context.Canceled), AttemptCanceled},
		{"wrapped deadline", fmt.Errorf("read: %w", context.DeadlineExceeded), AttemptCanceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			usage := artifact.Usage{InputTokens: new(15), CacheReadInputTokens: new(0)}
			calls := 0
			observer := AttemptObserver(func(gotCtx context.Context, a Attempt) {
				calls++
				if gotCtx != ctx || a.Service != "service" || a.Model != "resolved" || a.Outcome != tt.want {
					t.Errorf("unexpected observation: ctx=%v, attempt=%+v", gotCtx, a)
				}
				if a.ID == "" || seen[a.ID] {
					t.Errorf("attempt ID is missing or not unique: %q", a.ID)
				}
				seen[a.ID] = true
				if a.Usage.InputTokens == nil || *a.Usage.InputTokens != 15 || a.Usage.CacheReadInputTokens == nil || *a.Usage.CacheReadInputTokens != 0 || a.Usage.OutputTokens != nil {
					t.Fatalf("unexpected usage: %+v", a.Usage)
				}
				*a.Usage.InputTokens = 0
				*a.Usage.CacheReadInputTokens = 42
			})
			observer.Complete(ctx, "service", "resolved", usage, tt.err)
			if calls != 1 || *usage.InputTokens != 15 || *usage.CacheReadInputTokens != 0 {
				t.Fatal("observer must be called once with independent token counters")
			}
		})
	}
}
