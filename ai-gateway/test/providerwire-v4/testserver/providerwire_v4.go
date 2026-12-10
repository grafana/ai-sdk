package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	providerwirev4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
)

const providerWireV4Prefix = "/providerwire-v4"

var syntheticRawUsage = json.RawMessage(`{"input_tokens":32,"cache_read_input_tokens":18,"service_tier":"standard","inference_geo":"us","nested":{"tokens":[1,2]}}`)

type providerWireV4Stats struct {
	successCalls        atomic.Int64
	streamCalls         atomic.Int64
	executionFailures   atomic.Int64
	blockingCalls       atomic.Int64
	streamBlockingCalls atomic.Int64
	cancellations       atomic.Int64

	mu          sync.Mutex
	lastOptions provider.CallOptions
}

func (s *providerWireV4Stats) recordSuccess(options provider.CallOptions) {
	s.successCalls.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastOptions = options
}

func (s *providerWireV4Stats) options() provider.CallOptions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastOptions
}

type providerWireV4Model struct {
	kind  string
	stats *providerWireV4Stats
}

func hasHostedMCP(options provider.CallOptions) bool {
	value, ok := options.ProviderOptions["anthropic"].(provider.RawProviderOption)
	if !ok {
		return false
	}
	var root struct {
		MCPServers []json.RawMessage `json:"mcpServers"`
	}
	return json.Unmarshal(value.Raw, &root) == nil && len(root.MCPServers) > 0
}

func hostedMetadata(options provider.CallOptions) provider.ProviderMetadata {
	if hasHostedMCP(options) {
		return provider.ProviderMetadata{"anthropic": json.RawMessage(`{"type":"mcp-tool-use","serverName":"echo","private":"hidden"}`)}
	}
	return provider.ProviderMetadata{"anthropic": json.RawMessage(`{"caller":{"type":"direct"},"private":"hidden"}`)}
}

func hostedStage(options provider.CallOptions) (int, error) {
	if len(options.Tools) != 1 || options.Tools[0].Type != provider.ToolTypeProvider || options.Tools[0].ID != "anthropic.code_execution_20260120" || options.Tools[0].Args == nil || len(options.ProviderOptions) > 1 {
		return 0, errors.New("invalid hosted tool request")
	}
	stage := 0
	mcp := hasHostedMCP(options)
	for _, message := range options.Prompt {
		if message.Role != provider.RoleAssistant {
			continue
		}
		for _, part := range message.Content {
			if part.Type != provider.ContentPartTypeToolCall && part.Type != provider.ContentPartTypeToolResult {
				continue
			}
			metadata, ok := part.ProviderOptions["anthropic"].(provider.RawProviderOption)
			if !ok {
				return 0, errors.New("missing hosted tool metadata")
			}
			var fields struct {
				Caller struct {
					Type string `json:"type"`
				} `json:"caller"`
				Type       string `json:"type"`
				ServerName string `json:"serverName"`
			}
			if json.Unmarshal(metadata.Raw, &fields) != nil || part.ToolCallID != "call" || part.ToolName != "echo" {
				return 0, errors.New("invalid hosted tool history")
			}
			if !mcp {
				if fields.Caller.Type != "direct" {
					return 0, errors.New("invalid hosted caller metadata")
				}
			} else if fields.Type != "mcp-tool-use" || fields.ServerName != "echo" {
				return 0, errors.New("invalid hosted MCP metadata")
			}
			if part.Type == provider.ContentPartTypeToolCall {
				if !part.ProviderExecuted || stage != 0 {
					return 0, errors.New("invalid hosted call ownership")
				}
				stage = 1
			} else {
				if stage != 1 || part.Output == nil {
					return 0, errors.New("invalid hosted result")
				}
				stage = 2
			}
		}
	}
	return stage, nil
}

func hostedCallContent(options provider.CallOptions) provider.GenerateContentPart {
	return provider.GenerateContentPart{Type: provider.ContentToolCall, ToolCallID: "call", ToolName: "echo", Input: json.RawMessage(`{}`), ProviderExecuted: true, Dynamic: new(true), ProviderMetadata: hostedMetadata(options)}
}

func hostedResultContent(isError bool, options provider.CallOptions) provider.GenerateContentPart {
	return provider.GenerateContentPart{Type: provider.ContentToolResult, ToolCallID: "call", ToolName: "echo", Result: json.RawMessage(`{"result":"done"}`), IsError: isError, ProviderMetadata: hostedMetadata(options)}
}

func hostedCallStreamPart(options provider.CallOptions) provider.StreamPart {
	yes := true
	return provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "echo", Input: `{}`, ProviderExecuted: true, Dynamic: &yes, ProviderMetadata: hostedMetadata(options)}
}

func hostedResultStreamPart(isError bool, options provider.CallOptions) provider.StreamPart {
	return provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "echo", Result: json.RawMessage(`{"result":"done"}`), IsError: isError, ProviderMetadata: hostedMetadata(options)}
}

func (*providerWireV4Model) SpecificationVersion() string               { return "v4" }
func (*providerWireV4Model) Provider() string                           { return "test" }
func (m *providerWireV4Model) ModelID() string                          { return "private-" + m.kind }
func (*providerWireV4Model) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (m *providerWireV4Model) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	m.stats.streamCalls.Add(1)
	zero := 0
	one := 1
	two := 2
	switch m.kind {
	case "execution-failure":
		m.stats.executionFailures.Add(1)
		return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "native unavailable"})
	case "native-values", "native-empty", "native-partial", "native-absent":
		return scenarioNativeStream(m.kind), nil
	case "reasoning-files":
		m.stats.recordSuccess(options)
		meta := provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"file","reasoningEncryptedContent":null}`)}
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartReasoningFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeData}, ProviderMetadata: meta},
			provider.StreamPart{Type: provider.PartReasoningFile, MediaType: "image/png", Data: &provider.StreamFileData{Bytes: []byte{1, 2, 3}}, ProviderMetadata: provider.ProviderMetadata{}},
			provider.StreamPart{Type: provider.PartReasoningFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeURL, URL: "https://example.test/reasoning"}},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: &two, Reasoning: &two}}},
		)}, nil
	case "generated-files":
		m.stats.recordSuccess(options)
		meta := provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"file","reasoningEncryptedContent":null}`)}
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeData}, ProviderMetadata: meta},
			provider.StreamPart{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Bytes: []byte{1, 2, 3}}, ProviderMetadata: provider.ProviderMetadata{}},
			provider.StreamPart{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeURL, URL: "opaque:generated", OriginalURL: stringPointer("opaque:Original?token=application")}},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: &two, Reasoning: &two}}},
		)}, nil
	case "reasoning":
		m.stats.recordSuccess(options)
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartReasoningStart, ID: "1", ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"old","reasoningEncryptedContent":null}`)}},
			provider.StreamPart{Type: provider.PartReasoningStart, ID: "2"},
			provider.StreamPart{Type: provider.PartTextStart, ID: "1"},
			provider.StreamPart{Type: provider.PartReasoningDelta, ID: "1", Delta: "first "},
			provider.StreamPart{Type: provider.PartReasoningDelta, ID: "2", Delta: "second"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "1", Delta: "answer"},
			provider.StreamPart{Type: provider.PartReasoningEnd, ID: "2", ProviderMetadata: provider.ProviderMetadata{"anthropic": json.RawMessage(`{"signature":"end-signature"}`)}},
			provider.StreamPart{Type: provider.PartReasoningEnd, ID: "1", ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"final","reasoningEncryptedContent":"opaque"}`)}},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "1"},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}},
		)}, nil
	case "custom":
		m.stats.recordSuccess(options)
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: "custom-response", ModelID: "custom-model"},
			scenarioCustomStreamPart(scenarioCustom()[0]),
			provider.StreamPart{Type: provider.PartTextStart, ID: "text"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text", Delta: "answer"},
			scenarioCustomStreamPart(scenarioCustom()[1]),
			provider.StreamPart{Type: provider.PartTextEnd, ID: "text"},
			scenarioCustomStreamPart(scenarioCustom()[2]),
			scenarioCustomStreamPart(scenarioCustom()[3]),
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}},
		)}, nil
	case "unsupported-functionality":
		m.stats.recordSuccess(options)
		return nil, fmt.Errorf("test: unsupported tool content part type: custom: %w", provider.ErrUnsupportedFunctionality)
	case "citations":
		return &provider.StreamResult{Stream: scenarioStream(scenarioCitationStream()...)}, nil
	case "stream-interrupted":
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartTextStart, ID: "text"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text", Delta: "Partial answer"},
			provider.StreamPart{Type: provider.PartReasoningStart, ID: "reasoning"},
			provider.StreamPart{Type: provider.PartReasoningDelta, ID: "reasoning", Delta: "Thinking"},
			provider.StreamPart{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup"},
			provider.StreamPart{Type: provider.PartToolInputDelta, ID: "call", Delta: "{"},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonInterrupted}, Usage: &provider.Usage{}},
		)}, nil
	case "stream-superseded-text-late-delta":
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartTextStart, ID: "0"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "0", Delta: "Preamble"},
			provider.StreamPart{Type: provider.PartTextStart, ID: "1"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "0", Delta: " late"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "1"},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}},
		)}, nil
	case "sequential-segments-anthropic", "sequential-segments-openai":
		m.stats.recordSuccess(options)
		return &provider.StreamResult{Stream: scenarioStream(scenarioSequentialSegments(m.kind)...)}, nil
	case "sources":
		parts := []provider.StreamPart{}
		for _, source := range scenarioSources() {
			parts = append(parts, provider.StreamPart{Type: provider.PartSource, Source: &provider.SourceInfo{SourceType: source.SourceType, ID: source.ID, URL: source.URL, Title: source.Title, MediaType: source.MediaType, Filename: source.Filename, ProviderMetadata: source.ProviderMetadata}})
		}
		parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}})
		return &provider.StreamResult{Stream: scenarioStream(parts...)}, nil
	case "hosted-deferred", "hosted-deferred-error":
		m.stats.recordSuccess(options)
		stage, err := hostedStage(options)
		if err != nil {
			return nil, err
		}
		switch stage {
		case 0:
			return &provider.StreamResult{Stream: scenarioStream(hostedCallStreamPart(options), provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}, Usage: &provider.Usage{}})}, nil
		case 1:
			return &provider.StreamResult{Stream: scenarioStream(hostedResultStreamPart(m.kind == "hosted-deferred-error", options), provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}})}, nil
		default:
			return &provider.StreamResult{Stream: scenarioStream(provider.StreamPart{Type: provider.PartTextStart, ID: "final"}, provider.StreamPart{Type: provider.PartTextDelta, ID: "final", Delta: "finished"}, provider.StreamPart{Type: provider.PartTextEnd, ID: "final"}, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}})}, nil
		}
	case "stream-tool-arguments":
		var parts []provider.StreamPart
		for i, input := range []string{"", `{"service":`, "\"\\\n\t<>&\u2028\u2029"} {
			id := string(rune('a' + i))
			parts = append(parts,
				provider.StreamPart{Type: provider.PartToolInputStart, ID: id, ToolName: "weather"},
				provider.StreamPart{Type: provider.PartToolInputDelta, ID: id, Delta: input},
				provider.StreamPart{Type: provider.PartToolInputEnd, ID: id},
				provider.StreamPart{Type: provider.PartToolCall, ToolCallID: id, ToolName: "weather", Input: input},
			)
		}
		parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}, Usage: &provider.Usage{}})
		return &provider.StreamResult{Stream: scenarioStream(parts...)}, nil
	case "stream-tool-results":
		var parts []provider.StreamPart
		for i, value := range []string{"false", "0", `""`, "[]", "{}"} {
			id := string(rune('a' + i))
			parts = append(parts,
				provider.StreamPart{Type: provider.PartToolCall, ToolCallID: id, ToolName: "weather", Input: "{}"},
				provider.StreamPart{Type: provider.PartToolResult, ToolCallID: id, ToolName: "weather", Result: json.RawMessage(value), IsError: i == 4},
			)
		}
		parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}})
		return &provider.StreamResult{Stream: scenarioStream(parts...)}, nil
	case "stream-tools":
		m.stats.recordSuccess(options)
		for _, message := range options.Prompt {
			for _, part := range message.Content {
				if part.Type == provider.ContentPartTypeToolResult {
					validOutput := part.Output != nil && (part.Output.Type == provider.ToolOutputText && part.Output.Text == "sunny" || part.Output.Type == provider.ToolOutputJSON && string(part.Output.JSON) == `"sunny"`)
					if part.ToolCallID != "call-weather" || part.ToolName != "weather" || !validOutput {
						return nil, errors.New("invalid streaming continuation")
					}
					return &provider.StreamResult{Stream: scenarioStream(
						provider.StreamPart{Type: provider.PartTextStart, ID: "final"},
						provider.StreamPart{Type: provider.PartTextDelta, ID: "final", Delta: "It is sunny."},
						provider.StreamPart{Type: provider.PartTextEnd, ID: "final"},
						provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}},
					)}, nil
				}
			}
		}
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartToolInputStart, ID: "call-weather", ToolName: "weather"},
			provider.StreamPart{Type: provider.PartToolInputDelta, ID: "call-weather", Delta: ""},
			provider.StreamPart{Type: provider.PartToolInputDelta, ID: "call-weather", Delta: `{"city":"Rio"}`},
			provider.StreamPart{Type: provider.PartToolInputEnd, ID: "call-weather"},
			provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call-weather", ToolName: "weather", Input: `{"city":"Rio"}`},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}, Usage: &provider.Usage{}},
		)}, nil
	case "raw":
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartStreamStart},
			provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"type":"response.created","response":{"id":"resp_1","tools":[{"type":"mcp","server_label":"docs","headers":{"Authorization":"Bearer private-header"},"server_url":"https://user:private-pass@mcp.example/mcp?api_key=private-query&region=eu"}]}}`)},
			provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"},
			provider.StreamPart{Type: provider.PartRaw},
			provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage("{\"delta\":\"\xff\"}")},
			provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"response":{"tools":[{"type":"mcp","authorization":"private-ambiguous","\u0074ype":"function"}]}}`)},
			provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"text":"\ud800"}`)},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: "hello"},
			provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"type":"message_stop"}`)},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"},
			provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		)}, nil
	case "raw-usage", "raw-usage-empty":
		raw := syntheticRawUsage
		if m.kind == "raw-usage-empty" {
			raw = json.RawMessage(`{}`)
		}
		return &provider.StreamResult{Stream: scenarioStream(provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{Raw: raw}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}})}, nil
	case "success", "structured", "structured-invalid":
		m.stats.recordSuccess(options)
		stream := make(chan provider.StreamPart, 8)
		stream <- provider.StreamPart{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: provider.WarnOther, Message: "private warning"}}}
		stream <- provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: "stream-response-1", ModelID: "private-backend", Provider: "private-provider", Timestamp: time.Date(2026, 8, 23, 0, 0, 0, 0, time.UTC)}
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: ""}
		stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: scenarioOutputText(m.kind, "hello from Go stream")}
		stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{
			InputTokens:  provider.InputTokenUsage{Total: &two, NoCache: &one, CacheRead: &one, CacheWrite: &zero},
			OutputTokens: provider.OutputTokenUsage{Total: &one, Text: &one, Reasoning: &zero},
		}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "test-stop"}}
		close(stream)
		return &provider.StreamResult{Stream: stream}, nil
	case "structured-committed":
		m.stats.recordSuccess(options)
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartStreamStart},
			provider.StreamPart{Type: provider.PartTextStart, ID: "object"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "object", Delta: `{"value":`},
			provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 400, Message: "wrapper must not escape", Data: json.RawMessage(`{"error":{"message":"event detail","type":"schema_error","code":17}}`)})},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "object", Delta: `"ok"}`},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "object"},
			provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		)}, nil
	case "stream-key-errors":
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Data: json.RawMessage(`{"message":"configured-test-key own-byok-key","type":"configured-test-key","code":"configured-test-key"}`)})},
			provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: "configured-test-key"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"},
			provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, ProviderMetadata: provider.ProviderMetadata{"native": json.RawMessage(`{"opaque":"configured-test-key"}`)}},
		)}, nil
	case "stream-errors":
		stream := make(chan provider.StreamPart, 8)
		stream <- provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: http.StatusServiceUnavailable, Message: "private overload"})}
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: http.StatusUnauthorized, Message: "private dependency"})}
		stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: "after errors"}
		stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
		close(stream)
		return &provider.StreamResult{Stream: stream}, nil
	case "stream-status-less":
		return &provider.StreamResult{Stream: scenarioStream(
			provider.StreamPart{Type: provider.PartStreamStart},
			provider.StreamPart{Type: provider.PartRaw},
			provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "private native stream failure"})},
			provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: "after error"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"},
			provider.StreamPart{Type: provider.PartRaw},
			provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "private native stream failure"})},
		)}, nil
	case "stream-timeout", "stream-blocking":
		if m.kind == "stream-blocking" {
			m.stats.streamBlockingCalls.Add(1)
		}
		stream := make(chan provider.StreamPart)
		go func() {
			<-ctx.Done()
			m.stats.cancellations.Add(1)
			close(stream)
		}()
		return &provider.StreamResult{Stream: stream}, nil
	default:
		return nil, errors.New("providerwire test: unexpected stream call")
	}
}

func (m *providerWireV4Model) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	switch m.kind {
	case "selection-present", "selection-empty", "selection-absent":
		m.stats.recordSuccess(options)
		result := &provider.GenerateResult{
			Content:      []provider.GenerateContentPart{{Type: provider.ContentText, Text: "draft"}, {Type: provider.ContentText, Text: `{"ok":true}`}},
			FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop},
		}
		if m.kind == "selection-present" {
			result.StructuredOutputText = new(`{"ok":true}`)
		}
		if m.kind == "selection-empty" {
			result.StructuredOutputText = new("")
		}
		return result, nil

	case "execution-failure":
		m.stats.executionFailures.Add(1)
		return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "native unavailable"})
	case "native-values", "native-empty", "native-partial", "native-absent":
		return scenarioNativeValues(m.kind), nil
	case "reasoning-files":
		m.stats.recordSuccess(options)
		empty, data, url := provider.Base64DataContent(""), provider.BytesDataContent([]byte{1, 2, 3}), provider.URLDataContent("https://example.test/reasoning")
		two := 2
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{
			{Type: provider.ContentReasoningFile, MediaType: "image/png", Data: &empty, ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"file","reasoningEncryptedContent":null}`)}},
			{Type: provider.ContentReasoningFile, MediaType: "image/png", Data: &data, ProviderMetadata: provider.ProviderMetadata{}},
			{Type: provider.ContentReasoningFile, MediaType: "image/png", Data: &url},
		}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: &two, Reasoning: &two}}}, nil
	case "generated-files":
		m.stats.recordSuccess(options)
		empty, data, url := provider.Base64DataContent(""), provider.BytesDataContent([]byte{1, 2, 3}), provider.URLDataContent("opaque:generated")
		url.OriginalURL = stringPointer("opaque:Original?token=application")
		two := 2
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{
			{Type: provider.ContentFile, MediaType: "image/png", Data: &empty, ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"file","reasoningEncryptedContent":null}`)}},
			{Type: provider.ContentFile, MediaType: "image/png", Data: &data, ProviderMetadata: provider.ProviderMetadata{}},
			{Type: provider.ContentFile, MediaType: "image/png", Data: &url},
		}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: &two, Reasoning: &two}}}, nil
	case "reasoning":
		m.stats.recordSuccess(options)
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentReasoning, Text: "", ProviderMetadata: provider.ProviderMetadata{"anthropic": json.RawMessage(`{"signature":"end-signature"}`)}}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	case "custom":
		m.stats.recordSuccess(options)
		return &provider.GenerateResult{Content: append([]provider.GenerateContentPart{{Type: provider.ContentText, Text: "answer"}}, scenarioCustom()...), FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	case "unsupported-functionality":
		m.stats.recordSuccess(options)
		return nil, fmt.Errorf("test: unsupported tool content part type: custom: %w", provider.ErrUnsupportedFunctionality)
	case "citations":
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "answer", Citations: scenarioCitations()}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	case "sources":
		return &provider.GenerateResult{Content: scenarioSources(), FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	case "hosted-deferred", "hosted-deferred-error":
		m.stats.recordSuccess(options)
		stage, err := hostedStage(options)
		if err != nil {
			return nil, err
		}
		result := &provider.GenerateResult{FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}
		switch stage {
		case 0:
			result.Content = []provider.GenerateContentPart{hostedCallContent(options)}
			result.FinishReason.Unified = provider.FinishReasonToolCalls
		case 1:
			result.Content = []provider.GenerateContentPart{hostedResultContent(m.kind == "hosted-deferred-error", options)}
		default:
			result.Content = []provider.GenerateContentPart{{Type: provider.ContentText, Text: "finished"}}
		}
		return result, nil
	case "unary-tools", "unary-tools-provider-executed", "unary-tools-dynamic":
		m.stats.recordSuccess(options)
		for _, message := range options.Prompt {
			for _, part := range message.Content {
				if part.Type == provider.ContentPartTypeToolResult {
					if part.ToolCallID != "call-weather" || part.ToolName != "weather" || part.Output == nil || part.Output.Type != provider.ToolOutputText || part.Output.Text != "sunny" {
						return nil, errors.New("invalid function continuation")
					}
					return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "It is sunny."}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
				}
			}
		}
		call := provider.GenerateContentPart{Type: provider.ContentToolCall, ToolCallID: "call-weather", ToolName: "weather", Input: json.RawMessage(`{"city":"Rio"}`), ProviderMetadata: provider.ProviderMetadata{"private": json.RawMessage(`{"secret":"hidden"}`)}}
		call.ProviderExecuted = m.kind == "unary-tools-provider-executed"
		if m.kind == "unary-tools-dynamic" {
			yes := true
			call.Dynamic = &yes
		}
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: ""}, call}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls}}, nil
	case "raw":
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "hello"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	case "raw-usage", "raw-usage-empty":
		raw := syntheticRawUsage
		if m.kind == "raw-usage-empty" {
			raw = json.RawMessage(`{}`)
		}
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: provider.Usage{Raw: raw}}, nil
	case "success", "structured", "structured-invalid":
		m.stats.recordSuccess(options)
		zero := 0
		one := 1
		two := 2
		return &provider.GenerateResult{
			Content:      []provider.GenerateContentPart{{Type: provider.ContentText, Text: scenarioOutputText(m.kind, "hello from Go")}},
			FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "test-stop"},
			Usage: provider.Usage{
				InputTokens:  provider.InputTokenUsage{Total: &two, NoCache: &one, CacheRead: &one, CacheWrite: &zero},
				OutputTokens: provider.OutputTokenUsage{Total: &one, Text: &one, Reasoning: &zero},
			},
			Warnings: []provider.Warning{{Type: provider.WarnOther, Message: "server warning"}},
			Response: &provider.GenerateResponse{ResponseMetadata: provider.ResponseMetadata{
				ID: "private-response", ModelID: "private-backend-model", Provider: "private-provider",
			}},
		}, nil
	case "blocking":
		m.stats.blockingCalls.Add(1)
		<-ctx.Done()
		m.stats.cancellations.Add(1)
		return nil, ctx.Err()
	default:
		return nil, errors.New("providerwire test: unknown model behavior")
	}
}

type providerWireV4Scenario struct {
	runtime http.Handler
	stats   *providerWireV4Stats
}

func newProviderWireV4Scenario() (*providerWireV4Scenario, error) {
	stats := &providerWireV4Stats{}
	entries := make([]catalog.StaticEntry, 0, 32)
	for _, id := range []string{"selection-present", "selection-empty", "selection-absent", "generated-files", "structured", "structured-invalid", "native-values", "native-empty", "native-partial", "native-absent", "reasoning-files", "reasoning", "sources", "citations", "custom", "unsupported-functionality", "success", "raw", "raw-usage", "raw-usage-empty", "blocking", "stream-errors", "stream-status-less", "stream-timeout", "stream-blocking", "unary-tools", "unary-tools-provider-executed", "unary-tools-dynamic", "stream-tools", "stream-tool-results", "stream-tool-arguments", "hosted-deferred", "hosted-deferred-error", "sequential-segments-anthropic", "sequential-segments-openai", "stream-interrupted", "stream-superseded-text-late-delta"} {
		entries = append(entries, catalog.StaticEntry{
			Info:  catalog.ModelInfo{ID: id},
			Model: &providerWireV4Model{kind: id, stats: stats},
		})

	}
	entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: "execution-errors", Candidates: []catalog.ConfiguredCandidate{{Provider: "test", ProviderInstance: "configured", ModelID: "errors"}}}, Model: &providerWireV4Model{kind: "stream-errors", stats: stats}})
	ordered, err := fallback.New(&providerWireV4Model{kind: "setup-failure", stats: stats}, &providerWireV4Model{kind: "success", stats: stats})
	if err != nil {
		return nil, err
	}
	entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: "mapped-fallback"}, Model: ordered})
	structured, err := fallback.New(&providerWireV4Model{kind: "setup-failure", stats: stats}, &providerWireV4Model{kind: "structured", stats: stats})
	if err != nil {
		return nil, err
	}
	entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: "structured-fallback"}, Model: structured})
	committed, err := fallback.New(&providerWireV4Model{kind: "structured-committed", stats: stats}, &providerWireV4Model{kind: "success", stats: stats})
	if err != nil {
		return nil, err
	}
	entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: "structured-committed", Candidates: []catalog.ConfiguredCandidate{
		{ProviderInstance: "selected", Provider: "test", ModelID: "private-structured-committed"},
		{ProviderInstance: "unused", Provider: "test", ModelID: "private-success"},
	}}, Model: committed})
	executionModel, err := fallback.New(&providerWireV4Model{kind: "execution-failure", stats: stats}, &providerWireV4Model{kind: "success", stats: stats})
	if err != nil {
		return nil, err
	}
	entries = append(entries, catalog.StaticEntry{Info: catalog.ModelInfo{ID: "execution-fallback", Candidates: []catalog.ConfiguredCandidate{{Provider: "test", ProviderInstance: "primary", ModelID: "execution-failure"}, {Provider: "test", ProviderInstance: "secondary", ModelID: "success"}}}, Model: executionModel})
	resolver, err := catalog.NewStatic(entries)
	if err != nil {
		return nil, err
	}
	configured := execution.CatalogSelector(resolver)
	runtime, err := newWireHandler(execution.Config{
		ConfiguredAPIKeys: []string{"configured-test-key"},
		Selector: func(ctx context.Context, id string, options provider.CallOptions, gateway json.RawMessage) (execution.Selection, error) {
			if id == "unconfigured-key-errors" {
				return execution.Selection{ID: "request/errors", Model: &providerWireV4Model{kind: "stream-key-errors", stats: stats}}, nil
			}
			if id == "unconfigured-errors" {
				return execution.Selection{ID: "request/errors", Model: &providerWireV4Model{kind: "stream-errors", stats: stats}}, nil
			}
			return configured(ctx, id, options, gateway)
		},
		Limits: execution.Limits{
			StreamIdleDuration:  200 * time.Millisecond,
			StreamDrainDuration: 100 * time.Millisecond,
		},
	})
	if err != nil {
		return nil, err
	}
	return &providerWireV4Scenario{runtime: runtime, stats: stats}, nil
}

func scenarioSequentialSegments(kind string) []provider.StreamPart {
	usage := func(input, output int) *provider.Usage {
		return &provider.Usage{InputTokens: provider.InputTokenUsage{Total: &input}, OutputTokens: provider.OutputTokenUsage{Total: &output}}
	}
	text := func(id, delta string) []provider.StreamPart {
		return []provider.StreamPart{{Type: provider.PartTextStart, ID: id}, {Type: provider.PartTextDelta, ID: id, Delta: delta}, {Type: provider.PartTextEnd, ID: id}}
	}
	stop := provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "end_turn"}
	timestamp := time.Date(2026, time.October, 27, 12, 0, 0, 0, time.UTC)
	meta := func(id string) provider.StreamPart {
		return provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: id, ModelID: "segment-model", Timestamp: timestamp}
	}
	var parts []provider.StreamPart
	if kind == "sequential-segments-anthropic" {
		parts = append(parts, meta("msg_1"))
		parts = append(parts, text("0", "first ")...)
		parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &stop, Usage: usage(3, 4)}, provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"type":"message_start"}`)}, meta("msg_2"))
		parts = append(parts, text("0", "second")...)
		return append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &stop, Usage: usage(5, 6)})
	}
	parts = append(parts, meta("resp_1"))
	parts = append(parts, text("msg_1", "first ")...)
	parts = append(parts, meta("resp_2"))
	parts = append(parts, text("msg_2", "second")...)
	return append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &stop, Usage: usage(5, 6)})
}

func scenarioStream(parts ...provider.StreamPart) <-chan provider.StreamPart {
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return stream
}

func scenarioCustom() []provider.GenerateContentPart {
	return []provider.GenerateContentPart{
		{Type: provider.ContentCustom, Kind: "openai.compaction", ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"type":"compaction","itemId":"cmp_1","encryptedContent":"ENC","nested":{"none":null,"no":false,"zero":0,"empty":""}}`)}},
		{Type: provider.ContentCustom, Kind: "anthropic.fallback", ProviderMetadata: provider.ProviderMetadata{"anthropic": json.RawMessage(`{"type":"fallback","from":{"model":"a"},"to":{"model":"b"}}`)}},
		{Type: provider.ContentCustom, Kind: "example.future_block"},
		{Type: provider.ContentCustom, Kind: "example.empty", ProviderMetadata: provider.ProviderMetadata{}},
	}
}

func scenarioCustomStreamPart(part provider.GenerateContentPart) provider.StreamPart {
	return provider.StreamPart{Type: provider.PartCustom, Kind: part.Kind, ProviderMetadata: part.ProviderMetadata}
}

func scenarioSources() []provider.GenerateContentPart {
	return []provider.GenerateContentPart{
		{Type: provider.ContentSource, SourceType: provider.SourceTypeURL, ID: "backend-secret", URL: "https://example.com", Title: "URL"},
		{Type: provider.ContentSource, SourceType: provider.SourceTypeDocument, ID: "backend-secret", MediaType: "text/plain", Title: "", ProviderMetadata: provider.ProviderMetadata{"anthropic": json.RawMessage(`{"startPageNumber":1,"endPageNumber":2,"citedText":"private"}`)}},
		{Type: provider.ContentSource, SourceType: provider.SourceTypeDocument, ID: "file-native", MediaType: "application/octet-stream", Title: "file-private", Filename: "file-private", ProviderMetadata: provider.ProviderMetadata{"openai": json.RawMessage(`{"type":"file_path","fileId":"file-private","index":0}`)}},
	}
}

func (s *providerWireV4Scenario) register(mux *http.ServeMux) {
	strictRoute := http.StripPrefix(providerWireV4Prefix, s.runtime)
	mux.Handle("POST "+providerWireV4Prefix+providerwirev4.LanguageModelPath, strictRoute)
	mux.Handle("POST /function-tools"+providerwirev4.LanguageModelPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Access-Token") != "function-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.StripPrefix("/function-tools", s.runtime).ServeHTTP(w, r)
	}))
	mux.HandleFunc("GET "+providerWireV4Prefix+"/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{
			"successCalls":        s.stats.successCalls.Load(),
			"streamCalls":         s.stats.streamCalls.Load(),
			"executionFailures":   s.stats.executionFailures.Load(),
			"blockingCalls":       s.stats.blockingCalls.Load(),
			"streamBlockingCalls": s.stats.streamBlockingCalls.Load(),
			"cancellations":       s.stats.cancellations.Load(),
		})
	})
	// Test-only capture, never a production diagnostics surface.
	mux.HandleFunc("GET "+providerWireV4Prefix+"/options", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.stats.options())
	})
}

func registerProviderWireV4(mux *http.ServeMux) error {
	scenario, err := newProviderWireV4Scenario()
	if err != nil {
		return err
	}
	scenario.register(mux)
	return nil
}

func scenarioOutputText(kind, fallbackText string) string {
	switch kind {
	case "structured":
		return `{"value":"ok"}`
	case "structured-invalid":
		return `{"value":42}`
	default:
		return fallbackText
	}
}
func stringPointer(value string) *string { return &value }

func newWireHandler(config execution.Config) (http.Handler, error) {
	runtime, err := execution.New(config)
	if err != nil {
		return nil, err
	}
	return providerwirev4.New(runtime)
}
