// Package compaction summarizes older conversation turns without deleting
// them from the ledger. The caller appends a system summary and marks it
// with ledger.ControlStop. The active path then starts at that summary;
// the original turns remain available through ledger.Thread.AllTurns.
//
// # Explicit invocation
//
// The application decides when to compact, for example in a /compact
// handler. It supplies a compaction agent configured with
// cognitive.SingleShot. Summarize returns a system turn containing only
// text and a BoundaryInfo value describing what was summarized. It does
// not change the conversation or close the compaction agent.
//
//	compactAgent := agent.New("compactor",
//	    agent.WithProvider(prov),
//	    agent.WithSpec(spec),
//	    agent.WithPattern(&cognitive.SingleShot{}),
//	)
//	defer compactAgent.Close()
//	turn, info, err := compaction.Summarize(ctx, compactAgent, thread.Turns())
//	if err != nil {
//	    return err
//	}
//	if len(turn.Artifacts) == 0 {
//	    return nil // No turns to compact.
//	}
//	encoded, err := compaction.EncodeBoundaryInfo(info)
//	if err != nil {
//	    return err
//	}
//	thread.Append(turn.Role, turn.Artifacts...)
//	thread.SetControl(thread.CurrentTip, ledger.ControlStop)
//	thread.Meta().Set(compaction.MetaKeyBoundaryInfo, encoded)
//
// Applications using a durable repository are responsible for persisting
// the summary turn, tip, and control directive. For an in-memory session,
// the boundary metadata can be used to render compaction details. Mutate
// a thread only from its owning conversation pipeline, not concurrently
// with inference.
//
// If the model reaches its output limit, Summarize returns
// [ErrTruncatedSummary]. The caller must not append that partial result.
// Control the summary budget with models.Spec.MaxOutputTokens on the
// compaction agent; this package does not set a default.
//
// [NewTransform] passes state through unchanged: ledger.Thread.Turns
// applies the boundary when it resolves the active path.
package compaction
