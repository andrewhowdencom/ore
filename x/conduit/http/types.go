// Package http implements an HTTP handler library for the ore framework,
// exposing loop.Step conversation primitives over HTTP with NDJSON streaming
// and SSE ambient channels.
package http

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/loop"
	"go.opentelemetry.io/otel/propagation"
)

// artifactJSON is the JSON representation of any artifact type.
//
// Artifacts come in two on-disk shapes (both supported for
// backward compatibility; new code should use the wrapped form):
//
//  1. Wrapped: {"kind": "text", "data": {"kind":"text","content":"hi"}}.
//     This is the canonical form for the journal / loop wire format;
//     the registry on the artifact package dispatches via the inner
//     kind to a concrete factory.
//
//  2. Inline: {"kind": "text", "content": "hi"}. Legacy artifactJSON
//     shape that pre-dates the registry.
type artifactJSON struct {
	Kind       string          `json:"kind"`
	Data       json.RawMessage `json:"data,omitempty"`
	Content    string          `json:"content,omitempty"`
	ID         string          `json:"id,omitempty"`
	Name       string          `json:"name,omitempty"`
	Arguments  string          `json:"arguments,omitempty"`
	Display    string          `json:"display,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	IsError    bool            `json:"is_error,omitempty"`
	httpUsageFields
	usageCounts
	Usage *usageCounts `json:"usage,omitempty"`
	Index int          `json:"index,omitempty"`
	URL   string       `json:"url,omitempty"`
}

// textArtifactJSON is the JSON representation of artifact.Text
// (and TextDelta). Other artifacts use their own types below.
type textArtifactJSON struct {
	Kind    string `json:"kind"`
	Content string `json:"content,omitempty"`
}

type reasoningArtifactJSON struct {
	Kind    string `json:"kind"`
	Content string `json:"content,omitempty"`
}

type toolCallArtifactJSON struct {
	Kind      string `json:"kind"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	Index     int    `json:"index,omitempty"`
}

type toolResultArtifactJSON struct {
	Kind       string `json:"kind"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Content    string `json:"content,omitempty"`
	IsError    bool   `json:"is_error,omitempty"`
}

// usageCounts has the canonical count fields without a second kind tag.
type usageCounts artifact.Usage

type httpUsageFields struct {
	PromptTokens     *int `json:"prompt_tokens,omitempty"`
	CompletionTokens *int `json:"completion_tokens,omitempty"`
	TotalTokens      *int `json:"total_tokens,omitempty"`
	CacheReadTokens  *int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
	ThinkingTokens   *int `json:"thinking_tokens,omitempty"`
}

// httpUsage replaces a usage artifact at the HTTP encoder only. The
// additive payload is authoritative; legacy keys are a numeric projection.
type httpUsage struct{ artifact.Usage }

func (u httpUsage) MarshalJSON() ([]byte, error) {
	total, _ := u.TotalTokens()
	return json.Marshal(struct {
		Kind string `json:"kind"`
		httpUsageFields
		Usage usageCounts `json:"usage"`
	}{u.Kind(), httpUsageFields{
		PromptTokens:     legacyCount(u.InputTokens),
		CompletionTokens: legacyCount(u.OutputTokens),
		TotalTokens:      &total,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheWriteInputTokens,
		ThinkingTokens:   u.ReasoningOutputTokens,
	}, usageCounts(u.Usage)})
}

func legacyCount(count *int) *int {
	if count == nil {
		return new(0)
	}
	return count
}

func (dto artifactJSON) decodeUsage() artifact.Usage {
	if dto.Usage != nil {
		return artifact.Usage(*dto.Usage)
	}
	if direct := artifact.Usage(dto.usageCounts); direct != (artifact.Usage{}) {
		return direct
	}
	return artifact.Usage{
		InputTokens:           dto.PromptTokens,
		OutputTokens:          dto.CompletionTokens,
		CacheReadInputTokens:  dto.CacheReadTokens,
		CacheWriteInputTokens: dto.CacheWriteTokens,
		ReasoningOutputTokens: dto.ThinkingTokens,
	}
}

type imageArtifactJSON struct {
	Kind string `json:"kind"`
	URL  string `json:"url,omitempty"`
}

// turnJSON is the JSON representation of a ledger.Turn.
type turnJSON struct {
	ID        string         `json:"id,omitempty"`
	ParentID  string         `json:"parent_id,omitempty"`
	Role      string         `json:"role"`
	Artifacts []artifactJSON `json:"artifacts"`
	Timestamp string         `json:"timestamp,omitempty"`
}

// eventContextJSON is the JSON representation of an event context.Context.
type eventContextJSON struct {
	Provenance  string `json:"provenance,omitempty"`
	Traceparent string `json:"traceparent,omitempty"`
}

// turnCompleteEventJSON is the JSON representation of a TurnCompleteEvent.
type turnCompleteEventJSON struct {
	Kind    string            `json:"kind"`
	Turn    turnJSON          `json:"turn"`
	Context *eventContextJSON `json:"context,omitempty"`
}

// errorEventJSON is the JSON representation of an ErrorEvent.
type errorEventJSON struct {
	Kind    string            `json:"kind"`
	Message string            `json:"message"`
	Context *eventContextJSON `json:"context,omitempty"`
}

// artifactEventJSON is the JSON representation of an ArtifactEvent.
// It embeds artifactJSON so the artifact fields appear at the top level
// alongside the context envelope. The Context field is omitted when empty.
type artifactEventJSON struct {
	artifactJSON
	Context *eventContextJSON `json:"context,omitempty"`
}

// propertyOperationJSON is the JSON representation of a single
// PropertyOperation. Value is omitted when empty so delete ops and
// empty-string set ops produce compact wire shapes.
type propertyOperationJSON struct {
	Op    loop.PropertyOp `json:"op"`
	Key   string          `json:"key"`
	Value string          `json:"value,omitempty"`
}

// propertiesEventJSON is the JSON representation of a PropertiesEvent.
type propertiesEventJSON struct {
	Kind       string                  `json:"kind"`
	Operations []propertyOperationJSON `json:"operations"`
	Context    *eventContextJSON       `json:"context,omitempty"`
}

// lifecycleEventJSON is the JSON representation of a LifecycleEvent.
type lifecycleEventJSON struct {
	Kind    string            `json:"kind"`
	Phase   string            `json:"phase"`
	Context *eventContextJSON `json:"context,omitempty"`
}

// noticeEventJSON is the JSON representation of a NoticeEvent.
// Notice is the framework's unified ephemeral UI channel: every slash
// success, slash handler error (auto-converted), and other non-inference
// feedback reaches conduits through this kind. The Severity field lets
// conduits pick a rendering style; downstream consumers should ignore
// unknown severities and default to info styling.
type noticeEventJSON struct {
	Kind     string            `json:"kind"`
	Content  string            `json:"content"`
	Severity string            `json:"severity"`
	Context  *eventContextJSON `json:"context,omitempty"`
}

// eventContextFromJSON converts a JSON DTO pointer to a context.Context.
// Returns nil when the pointer is nil. If the DTO carries a traceparent,
// it is injected into the returned context via W3C TraceContext propagation.
func eventContextFromJSON(ctx *eventContextJSON) context.Context {
	if ctx == nil {
		return nil
	}
	result := loop.WithProvenance(context.Background(), ctx.Provenance)
	if ctx.Traceparent != "" {
		carrier := propagation.MapCarrier{}
		carrier.Set("traceparent", ctx.Traceparent)
		propagator := propagation.TraceContext{}
		result = propagator.Extract(result, carrier)
	}
	return result
}

// --- Marshal functions ---

// MarshalOutputEvent serializes a loop.OutputEvent to JSON bytes.
// It dispatches to the event's json.Marshaler implementation when
// available. Returns an error for unsupported event kinds.
func MarshalOutputEvent(event loop.OutputEvent) ([]byte, error) {
	switch e := event.(type) {
	case loop.ArtifactEvent:
		if usage, ok := e.Artifact.(artifact.Usage); ok {
			e.Artifact = httpUsage{usage}
			event = e
		}
	case loop.TurnCompleteEvent:
		cloned := false
		for i, a := range e.Turn.Artifacts {
			if usage, ok := a.(artifact.Usage); ok {
				if !cloned {
					e.Turn.Artifacts = slices.Clone(e.Turn.Artifacts)
					cloned = true
				}
				e.Turn.Artifacts[i] = httpUsage{usage}
			}
		}
		event = e
	}
	if m, ok := event.(json.Marshaler); ok {
		return m.MarshalJSON()
	}
	return nil, fmt.Errorf("unsupported event kind: %s", event.Kind())
}

// --- Unmarshal functions ---

// UnmarshalArtifact deserializes JSON bytes into an artifact.Artifact.
// It supports all core artifact kinds. Returns an error for unsupported
// kinds or malformed JSON.
func UnmarshalArtifact(data []byte) (artifact.Artifact, error) {
	var dto artifactJSON
	if err := json.Unmarshal(data, &dto); err != nil {
		return nil, err
	}
	return artifactFromJSON(dto)
}

// artifactFromJSON converts an artifactJSON DTO to a framework artifact.
// Returns an error for unsupported kinds.
//
// The DTO accepts two on-disk shapes:
//
//  1. Wrapped: {"kind": "text", "data": {"kind":"text","content":"hi"}}.
//     This is the canonical form for the journal / loop wire format;
//     the registry on the artifact package dispatches via the inner
//     kind to a concrete factory.
//
//  2. Inline: {"kind": "text", "content": "hi"}. This is the legacy
//     artifactJSON shape that pre-dates the registry. New code should
//     use the wrapped form, but we accept it for backward compatibility
//     with fixtures and clients speaking older protocols.
func artifactFromJSON(dto artifactJSON) (artifact.Artifact, error) {
	// Wrapped form: dispatch on the inner kind via Data.
	if len(dto.Data) > 0 && dto.Data[0] == '{' {
		return dispatchWrappedArtifact(dto)
	}
	// Inline form: legacy fields are read directly.
	return dispatchInlineArtifact(dto)
}

func dispatchWrappedArtifact(dto artifactJSON) (artifact.Artifact, error) {
	switch dto.Kind {
	case "text":
		var t textArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.Text{Content: t.Content}, nil
	case "text_delta":
		var t textArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.TextDelta{Content: t.Content}, nil
	case "reasoning":
		var t reasoningArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.Reasoning{Content: t.Content}, nil
	case "reasoning_delta":
		var t reasoningArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.ReasoningDelta{Content: t.Content}, nil
	case "tool_call":
		var t toolCallArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.ToolCall{ID: t.ID, Name: t.Name, Arguments: t.Arguments}, nil
	case "tool_call_delta":
		var t toolCallArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.ToolCallDelta{ID: t.ID, Name: t.Name, Arguments: t.Arguments, Index: t.Index}, nil
	case "tool_result":
		var t toolResultArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.ToolResult{ToolCallID: t.ToolCallID, Content: t.Content, IsError: t.IsError}, nil
	case "usage":
		var t artifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return t.decodeUsage(), nil
	case "image":
		var t imageArtifactJSON
		if err := json.Unmarshal(dto.Data, &t); err != nil {
			return nil, err
		}
		return artifact.Image{URL: t.URL}, nil
	default:
		return nil, fmt.Errorf("unsupported artifact kind: %s", dto.Kind)
	}
}

func dispatchInlineArtifact(dto artifactJSON) (artifact.Artifact, error) {
	switch dto.Kind {
	case "text":
		return artifact.Text{Content: dto.Content}, nil
	case "text_delta":
		return artifact.TextDelta{Content: dto.Content}, nil
	case "reasoning":
		return artifact.Reasoning{Content: dto.Content}, nil
	case "reasoning_delta":
		return artifact.ReasoningDelta{Content: dto.Content}, nil
	case "tool_call":
		return artifact.ToolCall{ID: dto.ID, Name: dto.Name, Arguments: dto.Arguments}, nil
	case "tool_call_delta":
		return artifact.ToolCallDelta{ID: dto.ID, Name: dto.Name, Arguments: dto.Arguments, Index: dto.Index}, nil
	case "tool_result":
		return artifact.ToolResult{ToolCallID: dto.ToolCallID, Content: dto.Content, IsError: dto.IsError}, nil
	case "usage":
		return dto.decodeUsage(), nil
	case "image":
		return artifact.Image{URL: dto.URL}, nil
	default:
		return nil, fmt.Errorf("unsupported artifact kind: %s", dto.Kind)
	}
}

// UnmarshalOutputEvent deserializes JSON bytes into a loop.OutputEvent.
// It handles "turn_complete", "error", "properties", "lifecycle",
// and all loop.ArtifactEvent types carrying artifact kinds.
// Returns an error for unsupported kinds or malformed JSON.
func UnmarshalOutputEvent(data []byte) (loop.OutputEvent, error) {
	var peek struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &peek); err != nil {
		return nil, err
	}

	switch peek.Kind {
	case "turn_complete":
		var dto turnCompleteEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		turn, err := turnFromJSON(dto.Turn)
		if err != nil {
			return nil, err
		}
		return loop.TurnCompleteEvent{Turn: turn, Ctx: eventContextFromJSON(dto.Context)}, nil
	case "error":
		var dto errorEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		return loop.ErrorEvent{Err: fmt.Errorf("%s", dto.Message), Ctx: eventContextFromJSON(dto.Context)}, nil
	case "properties":
		var dto propertiesEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		ops := make([]loop.PropertyOperation, len(dto.Operations))
		for i, op := range dto.Operations {
			ops[i] = loop.PropertyOperation{Op: op.Op, Key: op.Key, Value: op.Value}
		}
		return loop.PropertiesEvent{Operations: ops, Ctx: eventContextFromJSON(dto.Context)}, nil
	case "lifecycle":
		var dto lifecycleEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		return loop.LifecycleEvent{Phase: dto.Phase, Ctx: eventContextFromJSON(dto.Context)}, nil
	case "notice":
		var dto noticeEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		return loop.NoticeEvent{Notice: loop.Notice{
			Content:  dto.Content,
			Severity: severityFromJSON(dto.Severity),
		}, Ctx: eventContextFromJSON(dto.Context)}, nil
	default:
		// Treat as artifact.
		var dto artifactEventJSON
		if err := json.Unmarshal(data, &dto); err != nil {
			return nil, err
		}
		art, err := artifactFromJSON(dto.artifactJSON)
		if err != nil {
			return nil, err
		}
		return loop.ArtifactEvent{Artifact: art, Ctx: eventContextFromJSON(dto.Context)}, nil
	}
}

// turnFromJSON converts a turnJSON DTO to a ledger.Turn.
// Returns an error if any artifact in the turn has an unsupported kind.
func turnFromJSON(dto turnJSON) (ledger.Turn, error) {
	artifacts := make([]artifact.Artifact, len(dto.Artifacts))
	for i, artDTO := range dto.Artifacts {
		art, err := artifactFromJSON(artDTO)
		if err != nil {
			return ledger.Turn{}, fmt.Errorf("artifact at index %d: %w", i, err)
		}
		artifacts[i] = art
	}
	turn := ledger.Turn{
		ID:        dto.ID,
		ParentID:  dto.ParentID,
		Role:      ledger.Role(dto.Role),
		Artifacts: artifacts,
	}
	if dto.Timestamp != "" {
		ts, err := time.Parse(time.RFC3339Nano, dto.Timestamp)
		if err != nil {
			return ledger.Turn{}, fmt.Errorf("parse turn timestamp: %w", err)
		}
		turn.Timestamp = ts
	}
	return turn, nil
}

// severityFromJSON converts the wire-format severity string into a
// loop.Severity. The wire format is the canonical human label
// ("Success", "Info", "Warn", "Error") because the marshaller emits
// the same form via Severity.String(). Unknown or empty values fall
// back to SeverityInfo so unrecognised severities — including a
// client speaking a slightly older protocol — still render as a
// neutral informational message rather than being dropped.
func severityFromJSON(s string) loop.Severity {
	switch s {
	case "Success":
		return loop.SeveritySuccess
	case "Info":
		return loop.SeverityInfo
	case "Warn":
		return loop.SeverityWarn
	case "Error":
		return loop.SeverityError
	default:
		return loop.SeverityInfo
	}
}
