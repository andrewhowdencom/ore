package provider

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/andrewhowdencom/ore/artifact"
)

// AttemptOutcome describes how one adapter invocation ended.
type AttemptOutcome string

const (
	AttemptSucceeded AttemptOutcome = "succeeded"
	AttemptFailed    AttemptOutcome = "failed"
	AttemptCanceled  AttemptOutcome = "canceled" // Includes deadline expiration.
)

// Attempt is the completed observation of one concrete provider invocation,
// including failures before dispatch. It is not a billing receipt or proof
// that the request reached the service.
type Attempt struct {
	ID      string // Opaque identity, unique across attempts.
	Service string // Configured service identity, not the wire protocol.
	Model   string // Resolved request model; empty if not known.
	Outcome AttemptOutcome
	Usage   artifact.Usage // Unknown counters are nil; failed attempts may have partial usage.
}

// AttemptObserver is an opt-in callback configured at the adapter. It runs once
// per attempt, synchronously before Invoke returns, with the incoming context
// even if canceled. It should return promptly and must be safe to call
// concurrently. It receives its own copy of the counters, separate from the
// artifact stream.
type AttemptObserver func(context.Context, Attempt)

// Complete delivers the result of an adapter invocation to the observer. Wire
// adapters call it once, after streaming, with their latest normalized usage
// and the error they are returning. It does nothing for a nil observer.
func (observe AttemptObserver) Complete(ctx context.Context, service, model string, usage artifact.Usage, err error) {
	if observe == nil {
		return
	}
	observe(ctx, Attempt{ID: rand.Text(), Service: service, Model: model, Outcome: attemptOutcome(err), Usage: copyUsage(usage)})
}

func attemptOutcome(err error) AttemptOutcome {
	switch {
	case err == nil:
		return AttemptSucceeded
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return AttemptCanceled
	default:
		return AttemptFailed
	}
}

func copyUsage(u artifact.Usage) artifact.Usage {
	copyCount := func(count *int) *int {
		if count == nil {
			return nil
		}
		return new(*count)
	}
	return artifact.Usage{
		InputTokens:           copyCount(u.InputTokens),
		OutputTokens:          copyCount(u.OutputTokens),
		CacheReadInputTokens:  copyCount(u.CacheReadInputTokens),
		CacheWriteInputTokens: copyCount(u.CacheWriteInputTokens),
		ReasoningOutputTokens: copyCount(u.ReasoningOutputTokens),
	}
}
