package http

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/loop"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnmarshalArtifact(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    artifact.Artifact
		wantErr bool
	}{
		{
			name:  "text",
			input: `{"kind":"text","content":"hello"}`,
			want:  artifact.Text{Content: "hello"},
		},
		{
			name:  "text_delta",
			input: `{"kind":"text_delta","content":"he"}`,
			want:  artifact.TextDelta{Content: "he"},
		},
		{
			name:  "reasoning",
			input: `{"kind":"reasoning","content":"think"}`,
			want:  artifact.Reasoning{Content: "think"},
		},
		{
			name:  "reasoning_delta",
			input: `{"kind":"reasoning_delta","content":"th"}`,
			want:  artifact.ReasoningDelta{Content: "th"},
		},
		{
			name:  "tool_call",
			input: `{"kind":"tool_call","id":"1","name":"calc","arguments":"{\"a\":1}"}`,
			want:  artifact.ToolCall{ID: "1", Name: "calc", Arguments: `{"a":1}`},
		},
		{
			name:  "tool_call_delta",
			input: `{"kind":"tool_call_delta","id":"1","name":"calc","arguments":"{\""}`,
			want:  artifact.ToolCallDelta{ID: "1", Name: "calc", Arguments: `{"`},
		},
		{
			name:  "tool_result",
			input: `{"kind":"tool_result","tool_call_id":"1","content":"42","is_error":true}`,
			want:  artifact.ToolResult{ToolCallID: "1", Content: "42", IsError: true},
		},
		{
			name:  "usage",
			input: `{"kind":"usage","prompt_tokens":10,"completion_tokens":20,"total_tokens":30}`,
			want:  artifact.Usage{InputTokens: new(10), OutputTokens: new(20)},
		},
		{
			name:  "canonical usage overrides legacy placeholders",
			input: `{"kind":"usage","prompt_tokens":12,"completion_tokens":0,"total_tokens":12,"usage":{}}`,
			want:  artifact.Usage{},
		},
		{
			name:  "image",
			input: `{"kind":"image","url":"http://example.com/img.png"}`,
			want:  artifact.Image{URL: "http://example.com/img.png"},
		},
		{
			name:    "unsupported_kind",
			input:   `{"kind":"unknown"}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalArtifact([]byte(tt.input))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRoundTrip_Artifact(t *testing.T) {
	artifacts := []artifact.Artifact{
		artifact.Text{Content: "hello world"},
		artifact.TextDelta{Content: "he"},
		artifact.Reasoning{Content: "I should think about this"},
		artifact.ReasoningDelta{Content: "I sh"},
		artifact.ToolCall{ID: "tc-1", Name: "add", Arguments: `{"a":1,"b":2}`},
		artifact.ToolCallDelta{ID: "tc-1", Name: "add", Arguments: `{"a":1`},
		artifact.ToolResult{ToolCallID: "tc-1", Content: `3`, IsError: false},
		artifact.Usage{InputTokens: new(5), OutputTokens: new(10)},
		artifact.Image{URL: "https://example.com/cat.png"},
	}

	for _, art := range artifacts {
		t.Run(art.Kind(), func(t *testing.T) {
			data, err := json.Marshal(art)
			require.NoError(t, err)

			got, err := UnmarshalArtifact(data)
			require.NoError(t, err)
			assert.Equal(t, art, got)
		})
	}
}

func TestMarshalOutputEvent(t *testing.T) {
	tests := []struct {
		name    string
		event   loop.OutputEvent
		want    string
		wantErr bool
	}{
		{
			name:  "turn_complete",
			event: loop.TurnCompleteEvent{Turn: ledger.Turn{ID: "turn-1", Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hi"}}}},
			want:  `{"kind":"turn_complete","turn":{"id":"turn-1","role":"assistant","artifacts":[{"kind":"text","data":{"kind":"text","content":"hi"}}]}}`,
		},
		{
			name:  "error",
			event: loop.ErrorEvent{Err: errors.New("boom")},
			want:  `{"kind":"error","message":"boom"}`,
		},
		{
			name:  "lifecycle_done",
			event: loop.LifecycleEvent{Phase: "done"},
			want:  `{"kind":"lifecycle","phase":"done"}`,
		},
		{
			name:  "text_artifact",
			event: loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}},
			want:  `{"kind":"text","content":"hello"}`,
		},
		{
			name:  "text_delta_artifact",
			event: loop.ArtifactEvent{Artifact: artifact.TextDelta{Content: "he"}},
			want:  `{"kind":"text_delta","content":"he"}`,
		},
		{
			name:  "unsupported_artifact",
			event: loop.ArtifactEvent{Artifact: &unknownArtifact{}},
			want:  `{}`,
		},
		{
			name:  "properties",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}},
			want:  `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}]}`,
		},
		{
			name:  "lifecycle",
			event: loop.LifecycleEvent{Phase: "submitted"},
			want:  `{"kind":"lifecycle","phase":"submitted"}`,
		},
		{
			name:  "lifecycle_with_context",
			event: loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"lifecycle","phase":"done","context":{"provenance":"http"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

func TestUnmarshalOutputEvent(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    loop.OutputEvent
		wantErr bool
	}{
		{
			name:  "turn_complete",
			input: `{"kind":"turn_complete","turn":{"id":"turn-1","role":"assistant","artifacts":[{"kind":"text","data":{"kind":"text","content":"hi"}}]}}`,
			want:  loop.TurnCompleteEvent{Turn: ledger.Turn{ID: "turn-1", Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hi"}}}},
		},
		{
			name:  "error",
			input: `{"kind":"error","message":"boom"}`,
			want:  loop.ErrorEvent{Err: errors.New("boom")},
		},
		{
			name:  "lifecycle_done",
			input: `{"kind":"lifecycle","phase":"done"}`,
			want:  loop.LifecycleEvent{Phase: "done"},
		},
		{
			name:  "text_artifact",
			input: `{"kind":"text","content":"hello"}`,
			want:  loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}},
		},
		{
			name:  "properties",
			input: `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}]}`,
			want:  loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}},
		},
		{
			name:  "lifecycle",
			input: `{"kind":"lifecycle","phase":"submitted"}`,
			want:  loop.LifecycleEvent{Phase: "submitted"},
		},
		{
			name:  "lifecycle_with_context",
			input: `{"kind":"lifecycle","phase":"done","context":{"provenance":"http"}}`,
			want:  loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
		},
		{
			name:    "unknown_kind",
			input:   `{"kind":"something_else"}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalOutputEvent([]byte(tt.input))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRoundTrip_OutputEvent(t *testing.T) {
	events := []loop.OutputEvent{
		loop.TurnCompleteEvent{Turn: ledger.Turn{Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hello"}}}},
		loop.ErrorEvent{Err: errors.New("something went wrong")},
		loop.LifecycleEvent{Phase: "done"},
		loop.ArtifactEvent{Artifact: artifact.Text{Content: "some text"}},
		loop.ArtifactEvent{Artifact: artifact.TextDelta{Content: "so"}},
		loop.ArtifactEvent{Artifact: artifact.ToolCall{ID: "1", Name: "calc", Arguments: `{"a":1}`}},
		loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}, {Op: loop.PropertyOpSet, Key: "state", Value: "ready"}}},
		loop.LifecycleEvent{Phase: "submitted"},
		loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
	}

	for _, event := range events {
		t.Run(event.Kind(), func(t *testing.T) {
			data, err := MarshalOutputEvent(event)
			require.NoError(t, err)

			got, err := UnmarshalOutputEvent(data)
			require.NoError(t, err)
			assert.Equal(t, event, got)
		})
	}
}

func TestMarshalOutputEvent_WithContext(t *testing.T) {
	tests := []struct {
		name  string
		event loop.OutputEvent
		want  string
	}{
		{
			name:  "turn_complete_with_context",
			event: loop.TurnCompleteEvent{Turn: ledger.Turn{ID: "turn-1", Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hello"}}}, Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"turn_complete","turn":{"id":"turn-1","role":"assistant","artifacts":[{"kind":"text","data":{"kind":"text","content":"hello"}}]},"context":{"provenance":"http"}}`,
		},
		{
			name:  "error_with_context",
			event: loop.ErrorEvent{Err: errors.New("boom"), Ctx: loop.WithProvenance(context.Background(), "tui")},
			want:  `{"kind":"error","message":"boom","context":{"provenance":"tui"}}`,
		},
		{
			name:  "lifecycle_done_with_context",
			event: loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"lifecycle","phase":"done","context":{"provenance":"http"}}`,
		},
		{
			name:  "text_artifact_with_context",
			event: loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}, Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"text","content":"hello","context":{"provenance":"http"}}`,
		},
		{
			name:  "status_with_context",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}, Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}],"context":{"provenance":"http"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err)

			var gotMap, wantMap map[string]interface{}
			require.NoError(t, json.Unmarshal(got, &gotMap))
			require.NoError(t, json.Unmarshal([]byte(tt.want), &wantMap))
			assert.Equal(t, wantMap, gotMap)
		})
	}
}

func TestUnmarshalOutputEvent_WithContext(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  loop.OutputEvent
	}{
		{
			name:  "turn_complete_with_context",
			input: `{"kind":"turn_complete","turn":{"id":"turn-1","role":"assistant","artifacts":[{"kind":"text","data":{"kind":"text","content":"hello"}}]},"context":{"provenance":"http"}}`,
			want:  loop.TurnCompleteEvent{Turn: ledger.Turn{ID: "turn-1", Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hello"}}}, Ctx: loop.WithProvenance(context.Background(), "http")},
		},
		{
			name:  "error_with_context",
			input: `{"kind":"error","message":"boom","context":{"provenance":"tui"}}`,
			want:  loop.ErrorEvent{Err: errors.New("boom"), Ctx: loop.WithProvenance(context.Background(), "tui")},
		},
		{
			name:  "lifecycle_done_with_context",
			input: `{"kind":"lifecycle","phase":"done","context":{"provenance":"http"}}`,
			want:  loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
		},
		{
			name:  "text_artifact_with_context",
			input: `{"kind":"text","content":"hello","context":{"provenance":"http"}}`,
			want:  loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}, Ctx: loop.WithProvenance(context.Background(), "http")},
		},
		{
			name:  "status_with_context",
			input: `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}],"context":{"provenance":"http"}}`,
			want:  loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}, Ctx: loop.WithProvenance(context.Background(), "http")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalOutputEvent([]byte(tt.input))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMarshalOutputEvent_UnsupportedKind(t *testing.T) {
	_, err := MarshalOutputEvent(&bogusOutputEvent{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported event kind")
}

type bogusOutputEvent struct{}

func (b *bogusOutputEvent) Kind() string             { return "bogus" }
func (b *bogusOutputEvent) Context() context.Context { return context.Background() }

func TestMarshalOutputEvent_OmitEmptyContext(t *testing.T) {
	data, err := MarshalOutputEvent(loop.TurnCompleteEvent{
		Turn: ledger.Turn{Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hello"}}},
	})
	require.NoError(t, err)

	// Empty context should be omitted from JSON output
	assert.NotContains(t, string(data), "context")
	assert.NotContains(t, string(data), "provenance")
}

// customMarshalerEvent is a test-only OutputEvent that implements
// json.Marshaler, verifying the MarshalOutputEvent dispatch path.
type customMarshalerEvent struct {
	Value string
	Ctx   context.Context
}

func (c *customMarshalerEvent) Kind() string             { return "custom_marshaler" }
func (c *customMarshalerEvent) Context() context.Context { return c.Ctx }
func (c *customMarshalerEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]interface{}{
		"kind":  c.Kind(),
		"value": c.Value,
	})
}

func TestMarshalOutputEvent_CustomMarshaler(t *testing.T) {
	event := &customMarshalerEvent{Value: "hello"}
	data, err := MarshalOutputEvent(event)
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"custom_marshaler","value":"hello"}`, string(data))
}

func TestUsageHTTPProjection(t *testing.T) {
	u := artifact.Usage{OutputTokens: new(5), CacheReadInputTokens: new(0), ReasoningOutputTokens: new(2)}
	event := loop.ArtifactEvent{Artifact: u}
	data, err := MarshalOutputEvent(event)
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"usage","prompt_tokens":0,"completion_tokens":5,"total_tokens":0,"cache_read_tokens":0,"thinking_tokens":2,"usage":{"output_tokens":5,"cache_read_input_tokens":0,"reasoning_output_tokens":2}}`, string(data))
	decoded, err := UnmarshalOutputEvent(data)
	require.NoError(t, err)
	assert.Equal(t, event, decoded)

	turn := loop.TurnCompleteEvent{Turn: ledger.Turn{ID: "a", Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{u}}}
	data, err = MarshalOutputEvent(turn)
	require.NoError(t, err)
	decoded, err = UnmarshalOutputEvent(data)
	require.NoError(t, err)
	assert.Equal(t, turn, decoded)
	assert.Equal(t, u, turn.Turn.Artifacts[0], "encoding must not change the in-memory turn")
}

func TestArtifactJSON_ToolCallDelta_IndexRoundTrip(t *testing.T) {
	art := artifact.ToolCallDelta{Index: 2, ID: "tc-1", Name: "add", Arguments: "1"}
	data, err := json.Marshal(art)
	require.NoError(t, err)

	got, err := UnmarshalArtifact(data)
	require.NoError(t, err)
	td, ok := got.(artifact.ToolCallDelta)
	require.True(t, ok)
	assert.Equal(t, 2, td.Index)
	assert.Equal(t, "tc-1", td.ID)
	assert.Equal(t, "add", td.Name)
	assert.Equal(t, "1", td.Arguments)
}

func TestRoundTrip_PropertiesEvent(t *testing.T) {
	tests := []struct {
		name  string
		event loop.PropertiesEvent
		want  string
	}{
		{
			name:  "empty_map",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{}},
			want:  `{"kind":"properties","operations":[]}`,
		},
		{
			name:  "single_key",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc-123"}}},
			want:  `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc-123"}]}`,
		},
		{
			name:  "multiple_keys",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}, {Op: loop.PropertyOpSet, Key: "state", Value: "thinking..."}, {Op: loop.PropertyOpSet, Key: "model", Value: "gpt-4o"}}},
			want:  `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}, {"op":"set","key":"state","value":"thinking..."}, {"op":"set","key":"model","value":"gpt-4o"}]}`,
		},
		{
			name:  "with_context",
			event: loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}, Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"properties","operations":[{"op":"set","key":"thread_id","value":"abc"}],"context":{"provenance":"http"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))

			got, err := UnmarshalOutputEvent(data)
			require.NoError(t, err)
			assert.Equal(t, tt.event, got)
		})
	}
}

// TestPropertiesEvent_RoundTrip_DeleteOp verifies that a delete
// operation serializes to the compact wire shape (no "value" key) and
// round-trips through UnmarshalOutputEvent back into a PropertiesEvent
// with a PropertyOpDelete operation carrying the expected key.
func TestPropertiesEvent_RoundTrip_DeleteOp(t *testing.T) {
	event := loop.PropertiesEvent{
		Operations: []loop.PropertyOperation{
			{Op: loop.PropertyOpSet, Key: "k", Value: "v"},
			{Op: loop.PropertyOpDelete, Key: "stale"},
			{Op: loop.PropertyOpSet, Key: "other", Value: "kept"},
		},
	}

	data, err := MarshalOutputEvent(event)
	require.NoError(t, err)
	assert.JSONEq(t,
		`{"kind":"properties","operations":[{"op":"set","key":"k","value":"v"},{"op":"delete","key":"stale"},{"op":"set","key":"other","value":"kept"}]}`,
		string(data),
	)

	got, err := UnmarshalOutputEvent(data)
	require.NoError(t, err)

	pe, ok := got.(loop.PropertiesEvent)
	require.True(t, ok)
	require.Len(t, pe.Operations, 3)

	// Order is preserved on round-trip.
	assert.Equal(t, loop.PropertyOpSet, pe.Operations[0].Op)
	assert.Equal(t, "k", pe.Operations[0].Key)
	assert.Equal(t, "v", pe.Operations[0].Value)
	assert.Equal(t, loop.PropertyOpDelete, pe.Operations[1].Op)
	assert.Equal(t, "stale", pe.Operations[1].Key)
	assert.Equal(t, "", pe.Operations[1].Value, "delete op value is dropped on decode")
	assert.Equal(t, loop.PropertyOpSet, pe.Operations[2].Op)
	assert.Equal(t, "other", pe.Operations[2].Key)
	assert.Equal(t, "kept", pe.Operations[2].Value)
}

func TestRoundTrip_LifecycleEvent(t *testing.T) {
	tests := []struct {
		name  string
		event loop.LifecycleEvent
		want  string
	}{
		{
			name:  "submitted",
			event: loop.LifecycleEvent{Phase: "submitted"},
			want:  `{"kind":"lifecycle","phase":"submitted"}`,
		},
		{
			name:  "streaming",
			event: loop.LifecycleEvent{Phase: "streaming"},
			want:  `{"kind":"lifecycle","phase":"streaming"}`,
		},
		{
			name:  "done",
			event: loop.LifecycleEvent{Phase: "done"},
			want:  `{"kind":"lifecycle","phase":"done"}`,
		},
		{
			name:  "with_context",
			event: loop.LifecycleEvent{Phase: "done", Ctx: loop.WithProvenance(context.Background(), "http")},
			want:  `{"kind":"lifecycle","phase":"done","context":{"provenance":"http"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))

			got, err := UnmarshalOutputEvent(data)
			require.NoError(t, err)
			assert.Equal(t, tt.event, got)
		})
	}
}

func TestValidateEventSchemas(t *testing.T) {
	tests := []struct {
		name       string
		event      loop.OutputEvent
		schemaName string
	}{
		{
			name:       "text",
			event:      loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}},
			schemaName: "TextEvent",
		},
		{
			name:       "text_delta",
			event:      loop.ArtifactEvent{Artifact: artifact.TextDelta{Content: "he"}},
			schemaName: "TextDeltaEvent",
		},
		{
			name:       "reasoning",
			event:      loop.ArtifactEvent{Artifact: artifact.Reasoning{Content: "I should think about this"}},
			schemaName: "ReasoningEvent",
		},
		{
			name:       "reasoning_delta",
			event:      loop.ArtifactEvent{Artifact: artifact.ReasoningDelta{Content: "I sh"}},
			schemaName: "ReasoningDeltaEvent",
		},
		{
			name:       "tool_call",
			event:      loop.ArtifactEvent{Artifact: artifact.ToolCall{ID: "1", Name: "add", Arguments: `{"a":1}`}},
			schemaName: "ToolCallEvent",
		},
		{
			name:       "tool_call_delta",
			event:      loop.ArtifactEvent{Artifact: artifact.ToolCallDelta{ID: "1", Name: "add", Arguments: `{"a":1`, Index: 0}},
			schemaName: "ToolCallDeltaEvent",
		},
		{
			name:       "tool_result",
			event:      loop.ArtifactEvent{Artifact: artifact.ToolResult{ToolCallID: "1", Content: "3", IsError: false}},
			schemaName: "ToolResultEvent",
		},
		{
			name:       "usage",
			event:      loop.ArtifactEvent{Artifact: artifact.Usage{InputTokens: new(5), OutputTokens: new(10)}},
			schemaName: "UsageEvent",
		},
		{
			name:       "image",
			event:      loop.ArtifactEvent{Artifact: artifact.Image{URL: "https://example.com/cat.png"}},
			schemaName: "ImageEvent",
		},
		{
			name: "turn_complete",
			event: loop.TurnCompleteEvent{
				Turn: ledger.Turn{
					Role:      ledger.RoleAssistant,
					Artifacts: []artifact.Artifact{artifact.Text{Content: "hi"}},
				},
			},
			schemaName: "TurnCompleteEvent",
		},
		{
			name:       "error",
			event:      loop.ErrorEvent{Err: errors.New("boom")},
			schemaName: "ErrorEvent",
		},
		{
			name:       "properties",
			event:      loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}},
			schemaName: "PropertiesEvent",
		},
		{
			name:       "lifecycle_submitted",
			event:      loop.LifecycleEvent{Phase: "submitted"},
			schemaName: "LifecycleEvent",
		},
		{
			name:       "lifecycle_streaming",
			event:      loop.LifecycleEvent{Phase: "streaming"},
			schemaName: "LifecycleEvent",
		},
		{
			name:       "lifecycle_done",
			event:      loop.LifecycleEvent{Phase: "done"},
			schemaName: "LifecycleEvent",
		},
		{
			name:       "lifecycle_cancelled",
			event:      loop.LifecycleEvent{Phase: "cancelled"},
			schemaName: "LifecycleEvent",
		},
		{
			name:       "notice_success",
			event:      loop.NoticeEvent{Notice: loop.Notice{Content: "switched role", Severity: loop.SeveritySuccess}},
			schemaName: "NoticeEvent",
		},
		{
			name:       "notice_info",
			event:      loop.NoticeEvent{Notice: loop.Notice{Content: "Unknown command: /foo", Severity: loop.SeverityInfo}},
			schemaName: "NoticeEvent",
		},
		{
			name:       "notice_warn",
			event:      loop.NoticeEvent{Notice: loop.Notice{Content: "compaction truncated", Severity: loop.SeverityWarn}},
			schemaName: "NoticeEvent",
		},
		{
			name:       "notice_error",
			event:      loop.NoticeEvent{Notice: loop.Notice{Content: `role "foo" not found`, Severity: loop.SeverityError}},
			schemaName: "NoticeEvent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err, "marshal event")
			validateAgainstSchema(t, tt.schemaName, data)
		})
	}
}

func TestValidateEventSchemas_WithContext(t *testing.T) {
	ctx := loop.WithProvenance(context.Background(), "http")

	tests := []struct {
		name       string
		event      loop.OutputEvent
		schemaName string
	}{
		{
			name:       "text_with_context",
			event:      loop.ArtifactEvent{Artifact: artifact.Text{Content: "hello"}, Ctx: ctx},
			schemaName: "TextEvent",
		},
		{
			name:       "turn_complete_with_context",
			event:      loop.TurnCompleteEvent{Turn: ledger.Turn{Role: ledger.RoleAssistant, Artifacts: []artifact.Artifact{artifact.Text{Content: "hi"}}}, Ctx: ctx},
			schemaName: "TurnCompleteEvent",
		},
		{
			name:       "error_with_context",
			event:      loop.ErrorEvent{Err: errors.New("boom"), Ctx: ctx},
			schemaName: "ErrorEvent",
		},
		{
			name:       "properties_with_context",
			event:      loop.PropertiesEvent{Operations: []loop.PropertyOperation{{Op: loop.PropertyOpSet, Key: "thread_id", Value: "abc"}}, Ctx: ctx},
			schemaName: "PropertiesEvent",
		},
		{
			name:       "lifecycle_done_with_context",
			event:      loop.LifecycleEvent{Phase: "done", Ctx: ctx},
			schemaName: "LifecycleEvent",
		},
		{
			name:       "notice_with_context",
			event:      loop.NoticeEvent{Notice: loop.Notice{Content: "switched role", Severity: loop.SeveritySuccess}, Ctx: ctx},
			schemaName: "NoticeEvent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalOutputEvent(tt.event)
			require.NoError(t, err, "marshal event")
			validateAgainstSchema(t, tt.schemaName, data)
		})
	}
}

func TestUnmarshalOutputEvent_Notice(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  loop.NoticeEvent
	}{
		{
			name:  "success severity",
			input: `{"kind":"notice","content":"switched role","severity":"Success"}`,
			want:  loop.NoticeEvent{Notice: loop.Notice{Content: "switched role", Severity: loop.SeveritySuccess}},
		},
		{
			name:  "info severity",
			input: `{"kind":"notice","content":"Unknown command: /foo","severity":"Info"}`,
			want:  loop.NoticeEvent{Notice: loop.Notice{Content: "Unknown command: /foo", Severity: loop.SeverityInfo}},
		},
		{
			name:  "warn severity",
			input: `{"kind":"notice","content":"compaction truncated","severity":"Warn"}`,
			want:  loop.NoticeEvent{Notice: loop.Notice{Content: "compaction truncated", Severity: loop.SeverityWarn}},
		},
		{
			name:  "error severity",
			input: `{"kind":"notice","content":"role \"foo\" not found","severity":"Error"}`,
			want:  loop.NoticeEvent{Notice: loop.Notice{Content: `role "foo" not found`, Severity: loop.SeverityError}},
		},
		{
			name:  "unknown severity falls back to info",
			input: `{"kind":"notice","content":"hello","severity":"Bogus"}`,
			want:  loop.NoticeEvent{Notice: loop.Notice{Content: "hello", Severity: loop.SeverityInfo}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalOutputEvent([]byte(tt.input))
			require.NoError(t, err)
			n, ok := got.(loop.NoticeEvent)
			require.True(t, ok, "expected loop.NoticeEvent, got %T", got)
			assert.Equal(t, tt.want, n)
		})
	}
}

func TestRoundTrip_NoticeEvent(t *testing.T) {
	events := []loop.NoticeEvent{
		{Notice: loop.Notice{Content: "switched role", Severity: loop.SeveritySuccess}},
		{Notice: loop.Notice{Content: "Unknown command: /foo", Severity: loop.SeverityInfo}},
		{Notice: loop.Notice{Content: "compaction truncated", Severity: loop.SeverityWarn}},
		{Notice: loop.Notice{Content: `role "foo" not found`, Severity: loop.SeverityError}},
		{Notice: loop.Notice{Content: "with context", Severity: loop.SeverityInfo}, Ctx: loop.WithProvenance(context.Background(), "http")},
	}

	for _, event := range events {
		t.Run(event.Notice.Severity.String(), func(t *testing.T) {
			data, err := MarshalOutputEvent(event)
			require.NoError(t, err)

			got, err := UnmarshalOutputEvent(data)
			require.NoError(t, err)
			assert.Equal(t, event, got)
		})
	}
}

type unknownArtifact struct{}

func (u *unknownArtifact) Kind() string { return "unknown" }

func TestUnmarshalOutputEvent_MalformedJSON(t *testing.T) {
	_, err := UnmarshalOutputEvent([]byte(`{invalid`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid")
}

func TestUnmarshalOutputEvent_InvalidKindType(t *testing.T) {
	_, err := UnmarshalOutputEvent([]byte(`{"kind":123}`))
	require.Error(t, err)
}
