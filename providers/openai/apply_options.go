package openai

import (
	"encoding/json"
	"fmt"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"
)

const topLogprobsMax = 20

// applyResponseFormat maps a JSON response format to the Responses text.format.
// A schema produces a json_schema format honoring strict/name/description; an
// absent schema produces a json_object format. textVerbosity is also applied.
func applyResponseFormat(body *responses.ResponseNewParams, opts provider.CallOptions, popts OpenAIResponsesOptions) ([]provider.Warning, error) {
	var warnings []provider.Warning
	rf := opts.ResponseFormat

	var hasText bool
	text := responses.ResponseTextConfigParam{}

	if popts.TextFormat != nil {
		format, ws, err := normalizeTextFormat(*popts.TextFormat)
		if err != nil {
			return nil, fmt.Errorf("openai: textFormat: %w", err)
		}
		text.Format, hasText = format, true
		warnings = append(warnings, ws...)
	} else if rf != nil && rf.Type == provider.ResponseFormatJSON {
		hasText = true
		if len(rf.Schema) > 0 && !isJSONNull(rf.Schema) {
			strict := true
			if popts.StrictJSONSchema != nil {
				strict = *popts.StrictJSONSchema
			}
			schemaMap, schemaWarnings, err := normalizeOpenAIJSONSchema(rf.Schema)
			if err != nil {
				return nil, fmt.Errorf("openai: normalizing response schema: %w", err)
			}
			warnings = append(warnings, schemaWarnings...)
			name := "response"
			if rf.Name != nil {
				name = *rf.Name
			}
			cfg := responses.ResponseFormatTextJSONSchemaConfigParam{
				Name:   name,
				Schema: schemaMap,
				Strict: param.NewOpt(strict),
			}
			if rf.Description != "" {
				cfg.Description = param.NewOpt(rf.Description)
			}
			text.Format = responses.ResponseFormatTextConfigUnionParam{OfJSONSchema: &cfg}
		} else {
			text.Format = responses.ResponseFormatTextConfigUnionParam{
				OfJSONObject: &shared.ResponseFormatJSONObjectParam{},
			}
		}
	}

	if popts.TextVerbosity != "" {
		hasText = true
		text.Verbosity = responses.ResponseTextConfigVerbosity(popts.TextVerbosity)
	}

	if hasText {
		body.Text = text
	}
	return warnings, nil
}

// applyProviderOptions maps typed provider options onto the request body and
// emits warnings for conflicting or unsupported combinations.
func applyProviderOptions(body *responses.ResponseNewParams, popts OpenAIResponsesOptions, isReasoning bool, caps modelCapabilities) []provider.Warning {
	var warnings []provider.Warning

	if popts.Conversation != "" && popts.PreviousResponseID != "" {
		warnings = append(warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "conversation",
			Details: "conversation and previousResponseId cannot be used together",
		})
	}

	if popts.PreviousResponseID != "" {
		body.PreviousResponseID = param.NewOpt(popts.PreviousResponseID)
	}
	if popts.Conversation != "" {
		body.Conversation = responses.ResponseNewParamsConversationUnion{
			OfString: param.NewOpt(popts.Conversation),
		}
	}
	if popts.Instructions != "" {
		body.Instructions = param.NewOpt(popts.Instructions)
	}
	if popts.MaxToolCalls != nil {
		body.MaxToolCalls = param.NewOpt(*popts.MaxToolCalls)
	}
	if popts.ParallelToolCalls != nil {
		body.ParallelToolCalls = param.NewOpt(*popts.ParallelToolCalls)
	}
	if popts.Store != nil {
		body.Store = param.NewOpt(*popts.Store)
	}
	if popts.User != "" {
		body.User = param.NewOpt(popts.User)
	}
	if popts.PromptCacheKey != "" {
		body.PromptCacheKey = param.NewOpt(popts.PromptCacheKey)
	}
	if popts.SafetyIdentifier != "" {
		body.SafetyIdentifier = param.NewOpt(popts.SafetyIdentifier)
	}
	if popts.PromptCacheRetention != "" {
		if caps.supportsConfigurationUpdate {
			warnings = append(warnings, provider.Warning{
				Type: provider.WarnUnsupported, Feature: "promptCacheRetention",
				Details: "promptCacheRetention is not supported by GPT-6 and later models; use promptCacheOptions instead",
			})
		} else {
			body.PromptCacheRetention = responses.ResponseNewParamsPromptCacheRetention(popts.PromptCacheRetention)
		}
	}
	if popts.PromptCacheOptions != nil {
		cache := map[string]any{}
		if popts.PromptCacheOptions.Mode != "" {
			cache["mode"] = popts.PromptCacheOptions.Mode
		}
		if popts.PromptCacheOptions.TTL != "" {
			cache["ttl"] = popts.PromptCacheOptions.TTL
		}
		if popts.PromptCacheOptions.ComparisonResponseID != "" {
			cache["comparison_response_id"] = popts.PromptCacheOptions.ComparisonResponseID
		}
		body.SetExtraFields(map[string]any{"prompt_cache_options": cache})
	}
	if popts.Truncation != "" {
		body.Truncation = responses.ResponseNewParamsTruncation(popts.Truncation)
	}
	if len(popts.Metadata) > 0 {
		body.Metadata = shared.Metadata(popts.Metadata)
	}
	for _, cm := range popts.ContextManagement {
		entry := responses.ResponseNewParamsContextManagement{Type: cm.Type}
		if cm.CompactThreshold != nil {
			entry.CompactThreshold = param.NewOpt(*cm.CompactThreshold)
		}
		body.ContextManagement = append(body.ContextManagement, entry)
	}

	// Service tier with capability gating.
	if popts.ServiceTier != "" {
		switch popts.ServiceTier {
		case "flex":
			if !caps.supportsFlexProcessing {
				warnings = append(warnings, provider.Warning{
					Type:    provider.WarnUnsupported,
					Feature: "serviceTier",
					Details: "flex processing is only available for o3, o4-mini, and gpt-5 models",
				})
			} else {
				body.ServiceTier = responses.ResponseNewParamsServiceTier(popts.ServiceTier)
			}
		case "priority", "fast":
			if !caps.supportsPriorityProcessing {
				warnings = append(warnings, provider.Warning{
					Type:    provider.WarnUnsupported,
					Feature: "serviceTier",
					Details: "priority processing is only available for supported models (gpt-4, gpt-5, gpt-5-mini, o3, o4-mini) and requires Enterprise access. gpt-5-nano is not supported",
				})
			} else {
				body.ServiceTier = responses.ResponseNewParamsServiceTier(popts.ServiceTier)
			}
		default:
			body.ServiceTier = responses.ResponseNewParamsServiceTier(popts.ServiceTier)
		}
	}

	// Reasoning effort/summary warnings on non-reasoning models.
	if !isReasoning {
		if popts.ReasoningEffort != "" {
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "reasoningEffort",
				Details: "reasoningEffort is not supported for non-reasoning models",
			})
		}
		if len(popts.ReasoningSummary) > 0 && !isJSONNull(popts.ReasoningSummary) {
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "reasoningSummary",
				Details: "reasoningSummary is not supported for non-reasoning models",
			})
		}
		if popts.ReasoningMode != "" {
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "reasoningMode",
				Details: "reasoningMode is not supported for non-reasoning models",
			})
		}
		if popts.ReasoningContext != "" {
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "reasoningContext",
				Details: "reasoningContext is not supported for non-reasoning models",
			})
		}
	}

	return warnings
}

// applyIncludeAndReasoning populates the include array (logprobs, web search
// sources, code interpreter outputs, encrypted reasoning) and the reasoning
// effort/summary block for reasoning models.
func applyIncludeAndReasoning(body *responses.ResponseNewParams, popts OpenAIResponsesOptions, resolvedEffort string, isReasoning, restrictLogprobs, store, webSearchSourcesIncludeSupported bool, defaultReasoningSummary string, br *buildResult) []provider.Warning {
	var warnings []provider.Warning
	includes := map[responses.ResponseIncludable]bool{}
	for _, inc := range popts.Include {
		includes[responses.ResponseIncludable(inc)] = true
	}

	// Logprobs.
	var topLogprobs int64
	if popts.Logprobs != nil {
		if popts.Logprobs.Bool != nil && *popts.Logprobs.Bool {
			topLogprobs = topLogprobsMax
		} else if popts.Logprobs.Int != nil {
			topLogprobs = *popts.Logprobs.Int
		}
	}
	logprobsInclude := responses.ResponseIncludableMessageOutputTextLogprobs
	if restrictLogprobs && (topLogprobs > 0 || includes[logprobsInclude]) {
		delete(includes, logprobsInclude)
		warnings = append(warnings, provider.Warning{
			Type: provider.WarnUnsupported, Feature: "logprobs",
			Details: "logprobs is not supported for reasoning models",
		})
	} else if topLogprobs > 0 {
		body.TopLogprobs = param.NewOpt(topLogprobs)
		includes[logprobsInclude] = true
		br.logprobsRequested = true
	}

	if br.hasWebSearchTool && webSearchSourcesIncludeSupported && (popts.IncludeWebSearchSources == nil || *popts.IncludeWebSearchSources) {
		includes[responses.ResponseIncludableWebSearchCallActionSources] = true
	}
	if br.hasCodeInterpreterTool {
		includes[responses.ResponseIncludableCodeInterpreterCallOutputs] = true
	}

	// When store is false on a reasoning model, include encrypted reasoning so
	// reasoning items round-trip statelessly.
	if !store && isReasoning {
		includes[responses.ResponseIncludableReasoningEncryptedContent] = true
	}

	if len(includes) > 0 {
		var list []responses.ResponseIncludable
		// Deterministic order is enforced by conformance object comparison
		// (arrays preserved); we append in a stable canonical order.
		for _, inc := range includeOrder {
			if includes[inc] {
				list = append(list, inc)
				delete(includes, inc)
			}
		}
		for inc := range includes {
			list = append(list, inc)
		}
		body.Include = list
	}

	// Reasoning effort + summary block.
	if isReasoning {
		summary := popts.ReasoningSummary
		if len(summary) == 0 && resolvedEffort != "" && resolvedEffort != "none" && defaultReasoningSummary != "" {
			summary, _ = json.Marshal(defaultReasoningSummary)
		}
		hasSummary := len(summary) > 0 && !isJSONNull(summary)
		if resolvedEffort != "" || hasSummary || popts.ReasoningMode != "" || popts.ReasoningContext != "" {
			r := shared.ReasoningParam{}
			if resolvedEffort != "" {
				r.Effort = shared.ReasoningEffort(resolvedEffort)
			}
			extraFields := map[string]any{}
			if hasSummary {
				extraFields["summary"] = summary
			}
			if popts.ReasoningMode != "" {
				extraFields["mode"] = popts.ReasoningMode
			}
			if popts.ReasoningContext != "" {
				extraFields["context"] = popts.ReasoningContext
			}
			if len(extraFields) > 0 {
				r.SetExtraFields(extraFields)
			}
			body.Reasoning = r
		}
	}
	return warnings
}

// includeOrder defines the canonical ordering for include entries to keep
// request bodies stable across runs.
var includeOrder = []responses.ResponseIncludable{
	responses.ResponseIncludableReasoningEncryptedContent,
	responses.ResponseIncludableFileSearchCallResults,
	responses.ResponseIncludableWebSearchCallActionSources,
	responses.ResponseIncludableCodeInterpreterCallOutputs,
	responses.ResponseIncludableMessageOutputTextLogprobs,
	responses.ResponseIncludableMessageInputImageImageURL,
	responses.ResponseIncludableComputerCallOutputOutputImageURL,
}
