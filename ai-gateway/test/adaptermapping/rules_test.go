package adaptermapping

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type finishMapping struct {
	chat, messages, responses, incomplete string
}

var finishes = map[provider.UnifiedFinishReason]finishMapping{
	provider.FinishReasonStop:          {"stop", "end_turn", "completed", ""},
	provider.FinishReasonToolCalls:     {"tool_calls", "tool_use", "completed", ""},
	provider.FinishReasonLength:        {"length", "max_tokens", "incomplete", "max_output_tokens"},
	provider.FinishReasonContentFilter: {"content_filter", "refusal", "incomplete", "content_filter"},
	provider.FinishReasonError:         {},
	provider.FinishReasonInterrupted:   {},
	provider.FinishReasonOther:         {},
}

type failureMapping struct {
	http                            int
	chat, messages, responses, wire string
}

var (
	unsupportedOutput = failureMapping{502, "upstream_error", "api_error", "upstream_error", "upstream_error"}
	unclassifiedError = failureMapping{500, "internal_error", "api_error", "internal_error", "internal_error"}
	rateLimited       = failureMapping{429, "rate_limit_exceeded", "rate_limit_error", "rate_limit_exceeded", "rate_limit_exceeded"}
)

func streamFailure(part provider.StreamPart) failureMapping {
	if part.APICallError == nil {
		return unclassifiedError
	}
	switch status := part.APICallError.StatusCode; {
	case status == 429:
		return rateLimited
	case status == 503 || status == 529:
		return failureMapping{503, "unavailable", "overloaded_error", "unavailable", "overloaded"}
	case status == 408 || status == 504:
		return failureMapping{504, "timeout", "timeout_error", "timeout", "timeout"}
	case status >= 400 && status < 500:
		return failureMapping{424, "failed_dependency", "api_error", "failed_dependency", "failed_dependency"}
	case status >= 500 && status < 600:
		return unsupportedOutput
	case status == 0:
		return failureMapping{502, "upstream_error", "api_error", "upstream_error", "provider_error"}
	default:
		return unclassifiedError
	}
}

type callValue struct {
	ID, Name, Arguments string
}

type outputBlock struct {
	Kind      string
	Text      string
	Call      callValue
	Summaries []string
}

type nativePlan struct {
	failure    *failureMapping
	reason     string
	finish     finishMapping
	usage      provider.Usage
	blocks     []outputBlock
	textDeltas []string
	closedText []int
}

func expectedNative(t *testing.T, api string, g golden) nativePlan {
	t.Helper()
	var plan nativePlan
	var finished bool
	var activeText string
	texts, calls := map[string]int{}, map[string]int{}
	toolDeltas := map[string]string{}
	var summaries map[string]int
	var reasonIndex int
	fail := func(mapping failureMapping, reason string) nativePlan {
		plan.failure, plan.reason = &mapping, reason
		return plan
	}
	for _, p := range g.parts {
		if p.Type == provider.PartRaw {
			continue
		}
		if p.Type == provider.PartError {
			return fail(streamFailure(p), "provider error")
		}
		if finished && api != "messages" {
			return fail(unsupportedOutput, "another provider segment after finish")
		}
		switch p.Type {
		case provider.PartStreamStart, provider.PartResponseMeta:
		case provider.PartCustom:
			if p.Kind != "anthropic.message_start" && !(api == "messages" && p.Kind == "anthropic.fallback") {
				return fail(unsupportedOutput, "unsupported provider custom output: "+p.Kind)
			}
		case provider.PartReasoningStart:
			if api != "responses" {
				continue
			}
			if summaries == nil {
				summaries = map[string]int{}
				reasonIndex = len(plan.blocks)
				plan.blocks = append(plan.blocks, outputBlock{Kind: "reasoning"})
			}
			summaries[p.ID] = -1
		case provider.PartReasoningDelta:
			if api != "responses" || p.Delta == "" {
				continue
			}
			b := &plan.blocks[reasonIndex]
			if summaries[p.ID] == -1 {
				summaries[p.ID] = len(b.Summaries)
				b.Summaries = append(b.Summaries, "")
			}
			b.Summaries[summaries[p.ID]] += p.Delta
		case provider.PartReasoningEnd:
		case provider.PartTextStart:
			if activeText != "" {
				return fail(unclassifiedError, "only ProviderWire opts in to superseded text blocks")
			}
			activeText = p.ID
			summaries = nil
			texts[p.ID] = len(plan.blocks)
			plan.blocks = append(plan.blocks, outputBlock{Kind: "text"})
		case provider.PartTextDelta:
			index, ok := texts[p.ID]
			require.True(t, ok, "golden text delta without a start: %s", p.ID)
			plan.blocks[index].Text += p.Delta
			if p.Delta != "" {
				plan.textDeltas = append(plan.textDeltas, p.Delta)
			}
		case provider.PartTextEnd:
			plan.closedText = append(plan.closedText, texts[p.ID])
			activeText = ""
		case provider.PartToolInputStart, provider.PartToolCall:
			summaries = nil
			if !g.isClientFunction(p) {
				return fail(unsupportedOutput, "only JSON client functions are supported: "+p.ToolName)
			}
			if p.Type == provider.PartToolInputStart {
				calls[p.ID] = len(plan.blocks)
				plan.blocks = append(plan.blocks, outputBlock{Kind: "function", Call: callValue{ID: p.ID, Name: p.ToolName}})
				continue
			}
			args := p.Input
			if args == "" && api != "responses" {
				args = "{}"
			}
			if api != "chat" && !isJSONObject(args) {
				return fail(unsupportedOutput, "client function arguments must be a JSON object")
			}
			call := callValue{p.ToolCallID, p.ToolName, args}
			if index, ok := calls[p.ToolCallID]; ok {
				if deltas := toolDeltas[p.ToolCallID]; deltas != args && !(deltas == "" && args == "{}") {
					return fail(unsupportedOutput, "client function arguments contradict streamed deltas")
				}
				plan.blocks[index].Call = call
			} else {
				plan.blocks = append(plan.blocks, outputBlock{Kind: "function", Call: call})
			}
		case provider.PartToolInputDelta:
			toolDeltas[p.ID] += p.Delta
		case provider.PartToolInputEnd:
		case provider.PartToolResult:
			for _, historical := range g.history {
				if p.ToolCallID == historical.ToolCallID {
					return fail(unclassifiedError, "native requests cannot seed pending provider-executed tool history")
				}
			}
			return fail(unsupportedOutput, "no client representation for a provider tool result")
		case provider.PartFinish:
			require.NotNil(t, p.FinishReason)
			require.NotNil(t, p.Usage)
			mapping, exists := finishes[p.FinishReason.Unified]
			require.True(t, exists, "new V4 finish reason: %q", p.FinishReason.Unified)
			if mapping.chat == "" {
				return fail(unsupportedOutput, "no successful API finish for "+string(p.FinishReason.Unified))
			}
			if p.FinishReason.Unified == provider.FinishReasonStop && (p.FinishReason.Raw == "pause_turn" || p.FinishReason.Raw == "stop_sequence") {
				mapping.messages = p.FinishReason.Raw
			}
			if api != "messages" && p.Usage.OutputTokens.Total != nil && count(p.Usage.OutputTokens.Reasoning) > count(p.Usage.OutputTokens.Total) {
				return fail(unsupportedOutput, "reasoning tokens exceed the inclusive completion token count")
			}
			plan.finish, plan.usage, finished = mapping, *p.Usage, true
			if api == "chat" && mapping.chat != "length" && mapping.chat != "content_filter" {
				for _, call := range plan.calls() {
					if !isJSONObject(call.Arguments) {
						return fail(unsupportedOutput, "completed Chat function arguments must be a JSON object")
					}
				}
			}
		default:
			return fail(unsupportedOutput, "no client representation for "+string(p.Type))
		}
	}
	if !finished {
		return fail(unsupportedOutput, "stream closed without a finish")
	}
	return plan
}

func isJSONObject(raw string) bool {
	return strings.HasPrefix(strings.TrimSpace(raw), "{") && json.Valid([]byte(raw))
}

func checkOpenAIFailureTools(t *testing.T, g golden, plan nativePlan, emitted []callValue) {
	t.Helper()
	switch g.fixture {
	case "openai/recorded/computer-call/call-1", "openai/upstream/apply-patch-continuation/call-1", "openai/upstream/apply-patch-delete/call-1", "openai/upstream/client-tool-search-1/call-1":
		t.Run("expected-failure_undeclared-tool-exposed-before-error", func(t *testing.T) {
			for _, p := range g.parts {
				if (p.Type == provider.PartToolInputStart || p.Type == provider.PartToolCall) && !g.isClientFunction(p) {
					want := callValue{p.ToolCallID, p.ToolName, p.Input}
					if p.Type == provider.PartToolInputStart {
						want.ID = p.ID
						for _, delta := range g.parts {
							if delta.Type == provider.PartToolInputDelta && delta.ID == p.ID {
								want.Arguments += delta.Delta
							}
						}
					}
					assert.Equal(t, append(plan.calls(), want), emitted, "remove this expected failure once no undeclared tool reaches the client")
					return
				}
			}
			require.FailNow(t, "fixture no longer has an undeclared native operation")
		})
	default:
		checkCallPrefix(t, plan.calls(), emitted)
	}
}

func checkCallPrefix(t *testing.T, permitted, emitted []callValue) {
	t.Helper()
	require.LessOrEqual(t, len(emitted), len(permitted), "unexpected client functions: %v", emitted)
	for i, call := range emitted {
		assert.Equal(t, permitted[i].ID, call.ID, "client function ID at index %d", i)
		assert.Equal(t, permitted[i].Name, call.Name, "client function name at index %d", i)
	}
}

func (p nativePlan) calls() []callValue {
	var calls []callValue
	for _, block := range p.blocks {
		if block.Kind == "function" {
			calls = append(calls, block.Call)
		}
	}
	return calls
}
