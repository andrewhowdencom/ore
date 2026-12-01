package responses

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andrewhowdencom/ore/artifact"
	"github.com/andrewhowdencom/ore/ledger"
	"github.com/andrewhowdencom/ore/models"
	"github.com/andrewhowdencom/ore/provider"
	"github.com/andrewhowdencom/ore/tool"
	"github.com/andrewhowdencom/ore/x/provider/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestInvokeSerializesRequestAndTranslatesStream(t *testing.T) {
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer test", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Values("session-id"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"type":"response.output_text.delta","delta":"hello"}`,
			`data: {"type":"response.reasoning_summary_text.delta","delta":"thinking"}`,
			`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"call-1","name":"lookup","arguments":""}}`,
			`data: {"type":"response.function_call_arguments.delta","output_index":1,"call_id":"call-1","delta":"{\"q\":"}`,
			`data: {"type":"response.function_call_arguments.delta","output_index":1,"call_id":"call-1","delta":"\"ore\"}"}`,
			`data: {"type":"response.output_item.done","item":{"type":"reasoning","encrypted_content":"opaque"}}`,
			`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":2}}}}`,
			`data: [DONE]`, "",
		}, "\n\n"))
	}))
	defer server.Close()

	thread := ledger.NewThread()
	thread.Append(ledger.RoleSystem, artifact.Text{Content: "be useful"})
	thread.Append(ledger.RoleUser, artifact.Text{Content: "hi"}, artifact.Image{URL: "https://example.test/image.png"})
	thread.Append(ledger.RoleAssistant,
		artifact.Text{Content: "working"},
		artifact.ToolCall{ID: "old-call", Name: "lookup", Arguments: `{"q":"old"}`},
		artifact.ReasoningSignature{Provider: "openai", SubKind: "encrypted", Data: "old-opaque"},
	)
	thread.Append(ledger.RoleTool, artifact.ToolResult{ToolCallID: "old-call", Content: `{"ok":true}`})

	wire, err := New(
		WithEndpoint(server.URL),
		WithTracer(tp.Tracer("test")),
		WithRequestEditor(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer test")
			return nil
		}),
	)
	require.NoError(t, err)
	ch := make(chan artifact.Artifact, 16)
	err = wire.Invoke(context.Background(), thread, models.Spec{Name: "gpt-test", ThinkingLevel: models.ThinkingLevelHigh}, ch,
		provider.WithTools([]tool.Tool{{Name: "lookup", Description: "look up", Schema: map[string]any{"type": "object"}}}),
		WithSessionID("thread-1"),
	)
	require.NoError(t, err)
	close(ch)
	var got []artifact.Artifact
	for item := range ch {
		got = append(got, item)
	}

	assert.Equal(t, "gpt-test", captured["model"])
	assert.Equal(t, "be useful", captured["instructions"])
	assert.Equal(t, false, captured["store"])
	assert.Equal(t, true, captured["stream"])
	assert.Equal(t, "thread-1", captured["prompt_cache_key"])
	assert.Len(t, captured["tools"], 1)
	assert.Len(t, captured["input"], 5)
	require.Len(t, got, 8)
	assert.Equal(t, artifact.TextDelta{Content: "hello"}, got[0])
	assert.Equal(t, artifact.ReasoningDelta{Content: "thinking"}, got[1])
	assert.Equal(t, artifact.ToolCallDelta{Index: 1, ID: "call-1", Name: "lookup"}, got[2])
	assert.Equal(t, artifact.ReasoningSignature{Provider: "openai", SubKind: "encrypted", Data: "opaque"}, got[5])
	assert.Equal(t, artifact.StopReason{Reason: artifact.StopReasonToolUse}, got[6])
	assert.Equal(t, artifact.Usage{InputTokens: new(10), OutputTokens: new(5), CacheReadInputTokens: new(3), ReasoningOutputTokens: intPtr(2)}, got[7])
	ended := sr.Ended()
	require.Len(t, ended, 1)
	attrs := make(map[attribute.Key]attribute.Value)
	for _, attr := range ended[0].Attributes() {
		attrs[attr.Key] = attr.Value
	}
	assert.Equal(t, "thread-1", attrs["gen_ai.request.prompt_cache_key"].AsString())
	assert.Equal(t, int64(10), attrs["gen_ai.usage.input_tokens"].AsInt64())
	assert.Equal(t, int64(5), attrs["gen_ai.usage.output_tokens"].AsInt64())
	assert.Equal(t, int64(15), attrs["gen_ai.usage.total_tokens"].AsInt64())
	assert.Equal(t, int64(3), attrs["gen_ai.usage.cache_read.input_tokens"].AsInt64())
	assert.NotContains(t, attrs, attribute.Key("gen_ai.usage.cache_creation.input_tokens"))
	assert.Equal(t, int64(2), attrs["gen_ai.usage.reasoning.output_tokens"].AsInt64())
}

func TestResponseUsagePresence(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		want      *artifact.Usage
	}{
		{"missing", `null`, nil},
		{"empty details", `{"input_tokens":10,"input_tokens_details":{},"output_tokens_details":{}}`, &artifact.Usage{InputTokens: new(10)}},
		{"zero", `{"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}`, &artifact.Usage{CacheReadInputTokens: new(0), CacheWriteInputTokens: new(0), ReasoningOutputTokens: new(0)}},
		{"positive with null", `{"output_tokens":3,"input_tokens_details":{"cached_tokens":null,"cache_write_tokens":2}}`, &artifact.Usage{OutputTokens: new(3), CacheWriteInputTokens: new(2)}},
		{"malformed leaf", `{"output_tokens":3,"input_tokens_details":{"cached_tokens":"invalid","cache_write_tokens":2}}`, &artifact.Usage{OutputTokens: new(3), CacheWriteInputTokens: new(2)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ch := make(chan artifact.Artifact, 4)
			fixture := `data: {"type":"response.completed","response":{"usage":` + tt.raw + `}}` + "\n\n"
			require.NoError(t, (&streamState{}).consumeSSE(t.Context(), strings.NewReader(fixture), ch, nil))
			close(ch)
			var got []artifact.Usage
			for a := range ch {
				if u, ok := a.(artifact.Usage); ok {
					got = append(got, u)
				}
			}
			if tt.want == nil {
				require.Empty(t, got)
				return
			}
			require.Equal(t, []artifact.Usage{*tt.want}, got)
		})
	}
}

func TestInvokeHTTPErrorSupportsRetryClassifier(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "busy", http.StatusTooManyRequests)
	}))
	defer server.Close()
	wire, err := New(WithEndpoint(server.URL))
	require.NoError(t, err)
	err = wire.Invoke(context.Background(), ledger.NewThread(), models.Spec{Name: "gpt-test"}, make(chan artifact.Artifact, 1))
	require.Error(t, err)
	var httpErr retry.HTTPError
	require.True(t, errors.As(err, &httpErr))
	assert.Equal(t, http.StatusTooManyRequests, httpErr.StatusCode())
}

func TestConsumeSSERejectsMalformedEvent(t *testing.T) {
	err := (&streamState{}).consumeSSE(context.Background(), strings.NewReader("data: {nope}\n\n"), make(chan artifact.Artifact, 1), nil)
	require.ErrorContains(t, err, "decode SSE event")
}

func TestConsumeSSERequiresTerminalEvent(t *testing.T) {
	err := (&streamState{}).consumeSSE(context.Background(), strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"), make(chan artifact.Artifact, 1), nil)
	require.ErrorContains(t, err, "stream closed before response.completed")
}

func TestConsumeSSEAcceptsTopLevelResponseDone(t *testing.T) {
	ch := make(chan artifact.Artifact, 2)
	err := (&streamState{}).consumeSSE(context.Background(), strings.NewReader("data: {\"type\":\"response.done\",\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":2,\"total_tokens\":3}}\n\n"), ch, nil)
	require.NoError(t, err)
	assert.Equal(t, artifact.StopReason{Reason: artifact.StopReasonStop}, <-ch)
	assert.Equal(t, artifact.Usage{InputTokens: new(1), OutputTokens: new(2)}, <-ch)
}

func TestConsumeSSEPreservesFunctionCallIDAcrossArgumentDeltas(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_123","call_id":"call_456","name":"lookup","arguments":""}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_123","output_index":0,"delta":"{\"q\":"}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_123","output_index":0,"delta":"\"ore\"}"}`,
		`data: {"type":"response.completed","response":{"status":"completed"}}`,
		"",
	}, "\n\n")
	ch := make(chan artifact.Artifact, 4)

	require.NoError(t, (&streamState{}).consumeSSE(context.Background(), strings.NewReader(stream), ch, nil))
	close(ch)

	var accumulated artifact.Artifact
	for item := range ch {
		if delta, ok := item.(artifact.ToolCallDelta); ok {
			accumulated = delta.MergeInto(accumulated)
		}
	}
	assert.Equal(t, artifact.ToolCall{
		ID:        "call_456",
		Name:      "lookup",
		Arguments: `{"q":"ore"}`,
	}, accumulated)
}

func TestConsumeSSEReconcilesCompletedFunctionCalls(t *testing.T) {
	tests := []struct {
		name   string
		events []string
		want   map[int]artifact.ToolCall
	}{
		{
			name: "arguments only on completed item",
			events: []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"bash","arguments":""}}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"bash","arguments":"{\"command\":\"go test ./...\"}"}}`,
			},
			want: map[int]artifact.ToolCall{0: {ID: "call_1", Name: "bash", Arguments: `{"command":"go test ./..."}`}},
		},
		{
			name: "completed item repeats argument deltas",
			events: []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"q\":"}`,
				`{"type":"response.function_call_arguments.delta","call_id":"call_1","output_index":0,"delta":"\"ore\"}"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"ore\"}"}}`,
			},
			want: map[int]artifact.ToolCall{0: {ID: "call_1", Name: "lookup", Arguments: `{"q":"ore"}`}},
		},
		{
			name: "completed item finishes partial deltas and supplies call ID",
			events: []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","name":"lookup","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"q\":"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"ore\"}"}}`,
			},
			want: map[int]artifact.ToolCall{0: {ID: "call_1", Name: "lookup", Arguments: `{"q":"ore"}`}},
		},
		{
			name: "interleaved calls stay separate by output index",
			events: []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":""}}`,
				`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_2","call_id":"call_2","name":"bash","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"q\":\"ore\"}"}`,
				`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","id":"fc_2","call_id":"call_2","name":"bash","arguments":"{\"command\":\"pwd\"}"}}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"ore\"}"}}`,
			},
			want: map[int]artifact.ToolCall{
				0: {ID: "call_1", Name: "lookup", Arguments: `{"q":"ore"}`},
				1: {ID: "call_2", Name: "bash", Arguments: `{"command":"pwd"}`},
			},
		},
		{
			name: "completed item supplies missing name after deltas",
			events: []string{
				`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"q\":\"ore\"}"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"ore\"}"}}`,
			},
			want: map[int]artifact.ToolCall{0: {ID: "call_1", Name: "lookup", Arguments: `{"q":"ore"}`}},
		},
		{
			name: "completed item without earlier events",
			events: []string{
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"ore\"}"}}`,
			},
			want: map[int]artifact.ToolCall{0: {ID: "call_1", Name: "lookup", Arguments: `{"q":"ore"}`}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := make([]string, 0, len(tt.events)+2)
			for _, event := range tt.events {
				lines = append(lines, "data: "+event)
			}
			lines = append(lines, `data: {"type":"response.completed","response":{"status":"completed"}}`, "")
			ch := make(chan artifact.Artifact, 32)
			require.NoError(t, (&streamState{}).consumeSSE(context.Background(), strings.NewReader(strings.Join(lines, "\n\n")), ch, nil))
			close(ch)

			got := make(map[int]artifact.ToolCall)
			for item := range ch {
				if delta, ok := item.(artifact.ToolCallDelta); ok {
					got[delta.Index] = delta.MergeInto(got[delta.Index]).(artifact.ToolCall)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConsumeSSERejectsConflictingCompletedFunctionCall(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"lookup","arguments":""}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"q\":\"ore\"}"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"other\"}"}}`,
		"",
	}, "\n\n")
	err := (&streamState{}).consumeSSE(context.Background(), strings.NewReader(stream), make(chan artifact.Artifact, 4), nil)
	require.ErrorContains(t, err, "completed function call arguments differ")
}

func TestInvokeReturnsAfterTerminalEventWithoutWaitingForEOF(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	wire, err := New(WithEndpoint(server.URL))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = wire.Invoke(ctx, ledger.NewThread(), models.Spec{Name: "gpt-test"}, make(chan artifact.Artifact, 1))
	require.NoError(t, err)
}

func intPtr(value int) *int { return &value }
