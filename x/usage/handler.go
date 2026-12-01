package usage

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/loop"
)

// Track attaches a session-scoped usage tracker to a step. Each inference
// clears the latest counts; only a completed assistant turn contributes to
// the observed totals. Tool turns and duplicate streamed copies are ignored.
func Track() loop.Option {
	return func(step *loop.Step) {
		var state tracker
		loop.WithOnEmit(func(ctx context.Context, event loop.OutputEvent) {
			if ops := state.observe(event); len(ops) > 0 {
				step.Emit(ctx, loop.PropertiesEvent{Operations: ops, Ctx: event.Context()})
			}
		})(step)
	}
}

type tracker struct {
	mu                                 sync.Mutex
	awaiting                           bool
	inferences, totalKnown, cacheKnown int
	total, cacheRead, cacheInput       uint64
}

func (s *tracker) observe(event loop.OutputEvent) []loop.PropertyOperation {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch e := event.(type) {
	case loop.LifecycleEvent:
		if e.Phase == "submitted" {
			s.awaiting = true
			s.inferences++
			return s.properties(artifact.Usage{})
		}
	case loop.TurnCompleteEvent:
		if !s.awaiting || e.Turn.Role != ledger.RoleAssistant {
			return nil
		}
		s.awaiting = false
		for _, a := range e.Turn.Artifacts {
			if u, ok := a.(artifact.Usage); ok {
				if total, known := u.TotalTokens(); known {
					s.total += uint64(total)
					s.totalKnown++
				}
				if u.InputTokens != nil && u.CacheReadInputTokens != nil {
					s.cacheInput += uint64(*u.InputTokens)
					s.cacheRead += uint64(*u.CacheReadInputTokens)
					s.cacheKnown++
				}
				return s.properties(u)
			}
		}
	case loop.ErrorEvent:
		s.awaiting = false
	}
	return nil
}

func (s *tracker) properties(u artifact.Usage) []loop.PropertyOperation {
	ops := []loop.PropertyOperation{
		countProperty("sent", u.InputTokens),
		countProperty("received", u.OutputTokens),
		countProperty("thinking", u.ReasoningOutputTokens),
		countProperty("cache_read", u.CacheReadInputTokens),
		countProperty("cache_write", u.CacheWriteInputTokens),
		property("total_coverage", coverage(s.totalKnown, s.inferences)),
		property("cache_reuse_coverage", coverage(s.cacheKnown, s.inferences)),
	}
	total := ""
	if s.totalKnown > 0 {
		total = strconv.FormatUint(s.total, 10)
	}
	rate := ""
	if s.cacheInput > 0 {
		rate = fmt.Sprintf("%.1f%%", 100*float64(s.cacheRead)/float64(s.cacheInput))
	}
	return append(ops, property("total", total), property("cache_reuse", rate))
}

func coverage(known, all int) string {
	if known == all {
		return ""
	}
	return fmt.Sprintf("%d/%d calls (partial)", known, all)
}

func countProperty(key string, count *int) loop.PropertyOperation {
	if count == nil {
		return property(key, "")
	}
	return property(key, strconv.Itoa(*count))
}

func property(key, value string) loop.PropertyOperation {
	if value == "" {
		return loop.PropertyOperation{Op: loop.PropertyOpDelete, Key: key}
	}
	return loop.PropertyOperation{Op: loop.PropertyOpSet, Key: key, Value: value}
}
