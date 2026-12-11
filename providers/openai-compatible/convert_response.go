package openaicompatible

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/provider"
)

func parseGenerateResponse(body []byte, headers http.Header, providerName, metadataKey string, generateID func() string, preserveChat bool) (*provider.GenerateResult, error) {
	var parsed chatCompletionResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("openai: decoding response: %w", err)
	}
	if len(parsed.Choices) == 0 || parsed.Choices[0] == nil {
		return nil, fmt.Errorf("openai: response contained no choices")
	}

	choice := parsed.Choices[0]
	nativeContent := choice.Message.Content
	isArray := nativeContent.array != nil
	content := make([]provider.GenerateContentPart, 0, 2+len(nativeContent.array)+len(choice.Message.ToolCalls))
	reasoning := provider.GenerateContentPart{
		Type: provider.ContentReasoning,
		Text: choice.Message.ReasoningContent.selectText(choice.Message.Reasoning, isArray),
	}
	if isArray {
		if reasoning.Text != "" {
			content = append(content, reasoning)
		}
		content = append(content, nativeContent.array...)
	} else if nativeContent.text != "" {
		content = append(content, provider.GenerateContentPart{Type: provider.ContentText, Text: nativeContent.text})
	}
	hasRefusal := choice.Message.Refusal != ""
	if hasRefusal {
		content = append(content, provider.GenerateContentPart{
			Type: provider.ContentText,
			Text: string(choice.Message.Refusal),
		})
	}
	if !isArray && reasoning.Text != "" {
		content = append(content, reasoning)
	}
	for _, toolCall := range choice.Message.ToolCalls {
		id := toolCall.ID
		if id == "" {
			id = generateID()
		}
		part := provider.GenerateContentPart{
			Type:       provider.ContentToolCall,
			ToolCallID: id,
			ToolName:   toolCall.Function.Name,
			Input:      json.RawMessage(toolCall.Function.Arguments),
		}
		if meta := toolCallProviderMetadata(metadataKey, toolCall.ExtraContent); meta != nil {
			part.ProviderMetadata = meta
		}
		content = append(content, part)
	}

	metadata := responseProviderMetadata(metadataKey, parsed.Usage)
	var warnings []provider.Warning
	if preserveChat {
		chat, err := decodeChatCompletionMetadata(body, false)
		if err == nil {
			metadata, err = withChatCompletionMetadata(metadata, metadataKey, chat)
		}
		if err != nil {
			warnings = append(warnings, provider.Warning{Type: provider.WarnOther, Message: fmt.Sprintf("openai-compatible: dropping invalid chat metadata: %v", err)})
		}
	}
	return &provider.GenerateResult{
		Content:          content,
		Warnings:         warnings,
		FinishReason:     mapFinishReason(choice.FinishReason, hasRefusal),
		Usage:            convertUsage(parsed.Usage),
		ProviderMetadata: metadata,
		Response: &provider.GenerateResponse{
			ResponseMetadata: responseMetadata(parsed.ID, parsed.Model, providerName, parsed.Created),
			Headers:          flattenHeaders(headers),
			Body:             json.RawMessage(append([]byte(nil), body...)),
		},
	}, nil
}

func resolveMetadataKey(opts provider.ProviderOptions, providerName string) string {
	rawName := providerOptionsName(providerName)
	camelName := toCamelCase(rawName)
	if camelName != rawName {
		if _, ok := opts[camelName]; ok {
			return camelName
		}
	}
	return rawName
}

func responseMetadata(id, modelID, providerName string, created *int64) provider.ResponseMetadata {
	md := provider.ResponseMetadata{
		ID:       id,
		ModelID:  modelID,
		Provider: providerName,
	}
	if created != nil && *created != 0 {
		md.Timestamp = time.Unix(*created, 0).UTC()
	}
	return md
}

// mapFinishReason maps a Chat Completions finish reason. OpenAI reports a
// refusal as a completed response, so a refusal turns stop into content-filter.
func mapFinishReason(reason *string, hasRefusal bool) provider.FinishReason {
	if reason == nil {
		return provider.FinishReason{Unified: provider.FinishReasonOther}
	}
	switch *reason {
	case "stop":
		if hasRefusal {
			return provider.FinishReason{Unified: provider.FinishReasonContentFilter, Raw: *reason}
		}
		return provider.FinishReason{Unified: provider.FinishReasonStop, Raw: *reason}
	case "length":
		return provider.FinishReason{Unified: provider.FinishReasonLength, Raw: *reason}
	case "content_filter":
		return provider.FinishReason{Unified: provider.FinishReasonContentFilter, Raw: *reason}
	case "function_call", "tool_calls":
		return provider.FinishReason{Unified: provider.FinishReasonToolCalls, Raw: *reason}
	default:
		return provider.FinishReason{Unified: provider.FinishReasonOther, Raw: *reason}
	}
}

func convertUsage(usage *openAIUsage) provider.Usage {
	if usage == nil {
		return provider.Usage{}
	}

	inputTotal := intValue(usage.PromptTokens)
	outputTotal := intValue(usage.CompletionTokens)
	cacheRead := 0
	var cacheWrite *int
	if usage.PromptTokensDetails != nil {
		cacheRead = intValue(usage.PromptTokensDetails.CachedTokens)
		cacheWrite = usage.PromptTokensDetails.CacheWriteTokens
	}
	reasoning := 0
	if usage.CompletionTokensDetails != nil {
		reasoning = intValue(usage.CompletionTokensDetails.ReasoningTokens)
	}

	raw := json.RawMessage(append([]byte(nil), usage.Raw...))
	if len(raw) == 0 {
		raw, _ = json.Marshal(usage)
	}
	return provider.Usage{
		InputTokens: provider.InputTokenUsage{
			Total:      ptr(inputTotal),
			NoCache:    ptr(inputTotal - cacheRead - intValue(cacheWrite)),
			CacheRead:  ptr(cacheRead),
			CacheWrite: cacheWrite,
		},
		OutputTokens: provider.OutputTokenUsage{
			Total:     ptr(outputTotal),
			Text:      ptr(max(0, outputTotal-reasoning)),
			Reasoning: ptr(reasoning),
		},
		Raw: raw,
	}
}

func responseProviderMetadata(metadataKey string, usage *openAIUsage) provider.ProviderMetadata {
	if metadataKey == "" {
		return nil
	}

	payload := map[string]any{}
	if usage != nil && usage.CompletionTokensDetails != nil {
		if usage.CompletionTokensDetails.AcceptedPredictionTokens != nil {
			payload["acceptedPredictionTokens"] = *usage.CompletionTokensDetails.AcceptedPredictionTokens
		}
		if usage.CompletionTokensDetails.RejectedPredictionTokens != nil {
			payload["rejectedPredictionTokens"] = *usage.CompletionTokensDetails.RejectedPredictionTokens
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return provider.ProviderMetadata{metadataKey: raw}
}

func toolCallProviderMetadata(metadataKey string, extra *extraContent) provider.ProviderMetadata {
	if metadataKey == "" || extra == nil || extra.Google == nil || extra.Google.ThoughtSignature == "" {
		return nil
	}

	raw, err := json.Marshal(map[string]string{
		"thoughtSignature": extra.Google.ThoughtSignature,
	})
	if err != nil {
		return nil
	}
	return provider.ProviderMetadata{metadataKey: raw}
}

func intValue(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func ptr(v int) *int { return &v }

func flattenHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			out[k] = strings.Join(v, ", ")
		}
	}
	return out
}
