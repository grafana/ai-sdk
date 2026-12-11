package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_ToolMetadata(t *testing.T) {
	for _, tt := range []struct {
		name     string
		metadata json.RawMessage
		mode     string
		dynamic  bool
	}{
		{"success", json.RawMessage(`{"clientName":"private-attribution","nested":{"n":1}}`), "success", false},
		{"dynamic", json.RawMessage(`{"clientName":"private-attribution"}`), "success", true},
		{"empty", json.RawMessage(`{}`), "success", false},
		{"absent", nil, "success", false},
		{"execution error", json.RawMessage(`{"clientName":"private-attribution"}`), "error", false},
		{"invalid input", json.RawMessage(`{"clientName":"private-attribution"}`), "invalid", true},
		{"output conversion error", json.RawMessage(`{"clientName":"private-attribution"}`), "conversion", false},
		{"preliminary", json.RawMessage(`{"clientName":"private-attribution"}`), "preliminary", true},
		{"provider result", json.RawMessage(`{"clientName":"private-attribution"}`), "provider", false},
		{"provider error", json.RawMessage(`{"clientName":"private-attribution"}`), "provider-error", false},
		{"unknown provider", nil, "unknown-provider", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tool := Tool{Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				if tt.mode == "error" {
					return nil, errors.New("failed")
				}
				return json.RawMessage(`"ok"`), nil
			}}
			tool.Metadata = tt.metadata
			if tt.dynamic {
				tool.Type = UserToolDynamic
			}
			if tt.mode == "conversion" {
				tool.ToModelOutput = func(ToolOutputContext) (*provider.ToolResultOutput, error) {
					return nil, errors.New("conversion failed")
				}
			}
			if tt.mode == "preliminary" {
				tool.Execute = nil
				tool.ExecuteStream = func(_ context.Context, _ json.RawMessage, _ ToolExecutionOptions, emit func(json.RawMessage) error) error {
					return emit(json.RawMessage(`"partial"`))
				}
			}
			tools := ToolSet{"lookup": tool}
			if tt.mode == "unknown-provider" {
				tools = nil
			}
			providerExecuted := tt.mode == "provider" || tt.mode == "provider-error" || tt.mode == "unknown-provider"
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				raw, err := json.Marshal(opts)
				assert.NoError(t, err)
				assert.NotContains(t, string(raw), "private-attribution")
				assert.NotContains(t, string(raw), "toolMetadata")
				input := `{}`
				if tt.mode == "invalid" {
					input = `{`
				}
				ch := make(chan provider.StreamPart, 6)
				ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup", ProviderExecuted: providerExecuted}
				ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "lookup", Input: input, ProviderExecuted: providerExecuted}
				if providerExecuted {
					ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "lookup", Result: json.RawMessage(`"ok"`), IsError: tt.mode == "provider-error", ProviderExecuted: true}
				}
				ch <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
				close(ch)
				return &provider.StreamResult{Stream: ch}, nil
			}}
			var parts []TextStreamPart
			result := StreamText(context.Background(), model, WithTools(tools), OnChunk(func(p OnChunkState) { parts = append(parts, p.Chunk) }), WithStopWhen(StepCountIs(2)))
			var chunks []UIMessageChunk
			for c := range result.ToUIMessageStream() {
				chunks = append(chunks, c)
			}
			require.NoError(t, result.Err())
			count := 0
			for _, p := range parts {
				var metadata json.RawMessage
				switch p := p.(type) {
				case StreamToolInputStart:
					metadata = p.ToolMetadata
				case StreamToolCall:
					metadata = p.ToolMetadata
				case StreamToolResult:
					metadata = p.ToolMetadata
				case StreamToolError:
					metadata = p.ToolMetadata
				default:
					continue
				}
				assert.Equal(t, tt.metadata, metadata, "%T", p)
				count++
			}
			require.GreaterOrEqual(t, count, 3)
			for _, c := range chunks {
				switch c.Type {
				case ChunkToolInputStart, ChunkToolInputAvailable, ChunkToolInputError, ChunkToolOutputAvailable, ChunkToolOutputError:
					assert.Equal(t, tt.metadata, c.ToolMetadata, "chunk %s", c.Type)
				}
			}
			for _, call := range result.ToolCalls() {
				assert.Equal(t, tt.metadata, call.ToolMetadata)
			}
			for _, output := range result.ToolResults() {
				assert.Equal(t, tt.metadata, output.ToolMetadata)
			}
			for _, step := range result.Steps() {
				for _, c := range step.Content {
					var metadata json.RawMessage
					switch c := c.(type) {
					case ToolCallContent:
						metadata = c.ToolMetadata
					case ToolResultContent:
						metadata = c.ToolMetadata
					case ToolErrorContent:
						metadata = c.ToolMetadata
					default:
						continue
					}
					assert.Equal(t, tt.metadata, metadata, "%T", c)
				}
				raw, err := json.Marshal(step.Response.Messages)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), "private-attribution")
				assert.NotContains(t, string(raw), "toolMetadata")
			}
		})
	}
}

func TestToolMetadata_InputFallback(t *testing.T) {
	legacy := json.RawMessage(`{"legacy":true}`)
	for _, tt := range []struct {
		name     string
		metadata json.RawMessage
		want     json.RawMessage
	}{
		{"absent", nil, legacy},
		{"empty object", json.RawMessage(`{}`), json.RawMessage(`{}`)},
		{"application wins", json.RawMessage(`{"app":true}`), json.RawMessage(`{"app":true}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			meta := provider.ProviderMetadata{"toolMetadata": legacy}
			for _, part := range []TextStreamPart{
				StreamToolInputStart{ID: "call", ToolName: "lookup", ToolMetadata: tt.metadata, ProviderMetadata: meta},
				StreamToolCall{ToolCallID: "call", ToolName: "lookup", Input: json.RawMessage(`{}`), ToolMetadata: tt.metadata, ProviderMetadata: meta},
				StreamToolCall{ToolCallID: "call", ToolName: "lookup", Input: json.RawMessage(`{}`), Invalid: true, Error: errors.New("invalid"), ToolMetadata: tt.metadata, ProviderMetadata: meta},
			} {
				chunks := translateToChunks(part, uiMessageStreamConfig{})
				require.Len(t, chunks, 1)
				assert.JSONEq(t, string(tt.want), string(chunks[0].ToolMetadata))
			}
			for _, part := range []TextStreamPart{
				StreamToolResult{ToolCallID: "call", Output: json.RawMessage(`null`), ToolMetadata: tt.metadata, ProviderMetadata: meta},
				StreamToolError{ToolCallID: "call", Error: errors.New("failed"), ToolMetadata: tt.metadata, ProviderMetadata: meta},
			} {
				chunks := translateToChunks(part, uiMessageStreamConfig{})
				require.Len(t, chunks, 1)
				assert.Equal(t, tt.metadata, chunks[0].ToolMetadata)
				raw, err := json.Marshal(chunks[0])
				require.NoError(t, err)
				if tt.metadata == nil {
					var object map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(raw, &object))
					assert.NotContains(t, object, "toolMetadata")
				}
			}
		})
	}
}

func TestTypedTool_Metadata(t *testing.T) {
	metadata := json.RawMessage(`{"clientName":"typed"}`)
	tool, err := TypedTool(TypedToolDef[struct{}, string]{Metadata: metadata})
	require.NoError(t, err)
	assert.Equal(t, metadata, tool.Metadata)
}

func TestStreamText_ToolMetadataApprovalResume(t *testing.T) {
	metadata := json.RawMessage(`{"clientName":"current-application"}`)
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		raw, err := json.Marshal(opts)
		assert.NoError(t, err)
		assert.NotContains(t, string(raw), "current-application")
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	result := StreamText(context.Background(), model, WithModelMessages(
		provider.NewAssistantMessage(provider.ToolCallPart("call", "lookup", json.RawMessage(`{}`)), provider.ToolApprovalRequestPart("approval", "call", false)),
		provider.NewToolMessage(provider.ToolApprovalResponsePart("approval", true, "ok")),
	), WithTools(ToolSet{"lookup": {Metadata: metadata, Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		return json.RawMessage(`"ok"`), nil
	}}}))
	var outputs []UIMessageChunk
	for chunk := range result.ToUIMessageStream() {
		if chunk.Type == ChunkToolOutputAvailable {
			outputs = append(outputs, chunk)
		}
	}
	require.NoError(t, result.Err())
	require.Len(t, outputs, 1)
	assert.Equal(t, metadata, outputs[0].ToolMetadata)
}
