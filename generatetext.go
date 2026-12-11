package aisdk

import (
	"context"

	"github.com/grafana/ai-sdk/provider"
)

// GenerateTextResult holds the complete result of a non-streaming LLM call.
// Text, Reasoning, FinishReason, Response and ProviderMetadata describe the
// final step. Content, ToolCalls, ToolResults, Files, Sources and Warnings
// collect every step in order. ResponseMessages holds the full generated
// message history, including approval-generated tool messages produced before
// the first model call.
type GenerateTextResult struct {
	// StoppedBy explains why the invocation ended its tool loop.
	StoppedBy        StoppedBy
	Text             string
	Reasoning        []ReasoningOutput
	ToolCalls        []ToolCall
	ToolResults      []ToolResult
	Files            []GeneratedFile
	Sources          []Source
	FinishReason     provider.FinishReason
	Usage            provider.Usage
	TotalUsage       provider.Usage
	Steps            []StepResult
	Warnings         []provider.Warning
	Content          []ContentPart
	Response         ResponseMetadata
	ResponseMessages []provider.Message
	ProviderMetadata provider.ProviderMetadata
	Output           any
	OutputError      error
}

// GenerateText performs a non-streaming LLM call. It runs StreamText
// internally and blocks until the stream completes, returning a
// populated result or the first error encountered. Unlike StreamText, an
// approval continuation also adds execution-denied results for denied
// provider-executed tool calls, carrying the approval ID in the OpenAI
// provider options so the provider can correlate them.
func GenerateText(ctx context.Context, model provider.LanguageModel, opts ...GenerateOption) (*GenerateTextResult, error) {
	cfg := buildGenerateConfig(opts)
	timeoutWarnings := generateTimeoutWarnings(cfg.timeout)
	result := streamTextWithConfig(ctx, model, cfg.toStreamConfig())

	for range result.FullStream() {
	}

	result.Wait()

	if err := result.Err(); err != nil {
		return nil, err
	}
	if err := result.abortError(); err != nil {
		return nil, err
	}

	return streamResultToGenerateResult(result, timeoutWarnings), nil
}

func streamResultToGenerateResult(result *StreamTextResult, timeoutWarnings []provider.Warning) *GenerateTextResult {
	return &GenerateTextResult{
		StoppedBy:        result.stoppedBy,
		Text:             result.Text(),
		Reasoning:        result.Reasoning(),
		ToolCalls:        result.ToolCalls(),
		ToolResults:      result.ToolResults(),
		Files:            result.Files(),
		Sources:          result.Sources(),
		FinishReason:     result.FinishReason(),
		Usage:            result.Usage(),
		TotalUsage:       result.TotalUsage(),
		Steps:            result.Steps(),
		Warnings:         append(timeoutWarnings, result.Warnings()...),
		Content:          result.Content(),
		Response:         result.Response(),
		ResponseMessages: result.ResponseMessages(),
		ProviderMetadata: result.ProviderMetadata(),
		Output:           result.OutputValue(),
		OutputError:      result.OutputError(),
	}
}
