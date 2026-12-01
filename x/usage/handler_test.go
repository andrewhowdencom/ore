package usage

import (
	"context"
	"errors"
	"testing"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/loop"
	"github.com/andrewhowdencom/ore/models"
	"github.com/andrewhowdencom/ore/provider"
	"github.com/stretchr/testify/require"
)

func TestTrack(t *testing.T) {
	var latest = make(map[string]string)
	st := ledger.NewThread()
	step := loop.New(Track(), loop.WithState(st), loop.WithOnEmit(func(_ context.Context, event loop.OutputEvent) {
		if e, ok := event.(loop.PropertiesEvent); ok {
			for _, op := range e.Operations {
				if op.Op == loop.PropertyOpDelete {
					delete(latest, op.Key)
				} else {
					latest[op.Key] = op.Value
				}
			}
		}
	}))
	t.Cleanup(func() { require.NoError(t, step.Close()) })
	_, err := step.Submit(t.Context(), st, ledger.RoleUser, artifact.Text{Content: "look it up"})
	require.NoError(t, err)

	// Two inferences in the same user turn, separated by a tool result.
	first := response{arts: []artifact.Artifact{
		artifact.ToolCall{ID: "call", Name: "lookup"},
		artifact.Usage{InputTokens: new(100), OutputTokens: new(10), CacheReadInputTokens: new(0), ReasoningOutputTokens: new(0)},
	}}
	_, err = step.Turn(t.Context(), st, models.Spec{}, first)
	require.NoError(t, err)
	require.Equal(t, "110", latest["total"])
	require.Equal(t, "0", latest["cache_read"])
	require.Equal(t, "0", latest["thinking"])
	require.Equal(t, "0.0%", latest["cache_reuse"])
	_, err = step.Submit(t.Context(), st, ledger.RoleTool, artifact.ToolResult{ToolCallID: "call", Content: "answer"})
	require.NoError(t, err)

	second := response{arts: []artifact.Artifact{artifact.Usage{InputTokens: new(300), OutputTokens: new(10), CacheReadInputTokens: new(150)}}}
	_, err = step.Turn(t.Context(), st, models.Spec{}, second)
	require.NoError(t, err)
	require.Equal(t, "420", latest["total"])
	require.Equal(t, "37.5%", latest["cache_reuse"])
	require.NotContains(t, latest, "thinking")
	require.NotContains(t, latest, "cache_reuse_coverage")

	_, err = step.Turn(t.Context(), st, models.Spec{}, response{arts: []artifact.Artifact{artifact.Usage{InputTokens: new(600), OutputTokens: new(10)}}})
	require.NoError(t, err)
	require.Equal(t, "1030", latest["total"])
	require.Equal(t, "37.5%", latest["cache_reuse"])
	require.Equal(t, "2/3 calls (partial)", latest["cache_reuse_coverage"])

	_, err = step.Turn(t.Context(), st, models.Spec{}, response{arts: []artifact.Artifact{artifact.Text{Content: "unmeasured"}}})
	require.NoError(t, err)
	require.NotContains(t, latest, "sent")
	require.NotContains(t, latest, "received")
	require.NotContains(t, latest, "cache_read")
	require.Equal(t, "3/4 calls (partial)", latest["total_coverage"])
	require.Equal(t, "2/4 calls (partial)", latest["cache_reuse_coverage"])
}

func TestTrackDoesNotCountIncompleteStream(t *testing.T) {
	var latest loop.PropertiesEvent
	step := loop.New(Track(), loop.WithOnEmit(func(_ context.Context, e loop.OutputEvent) {
		if p, ok := e.(loop.PropertiesEvent); ok {
			latest = p
		}
	}))
	t.Cleanup(func() { require.NoError(t, step.Close()) })
	st := ledger.NewThread()
	broken := errors.New("connection interrupted")
	_, err := step.Turn(t.Context(), st, models.Spec{}, response{arts: []artifact.Artifact{artifact.Usage{InputTokens: new(1), OutputTokens: new(2)}}, err: broken})
	require.ErrorIs(t, err, broken)
	require.Contains(t, latest.Operations, property("total", ""))
	require.Contains(t, latest.Operations, property("total_coverage", "0/1 calls (partial)"))
}

type response struct {
	arts []artifact.Artifact
	err  error
}

func (r response) Invoke(_ context.Context, _ ledger.State, _ models.Spec, ch chan<- artifact.Artifact, _ ...provider.InvokeOption) error {
	for _, a := range r.arts {
		ch <- a
	}
	return r.err
}
