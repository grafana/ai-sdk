package openai

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"
)

// buildResult threads conversion metadata from buildParams out to the response
// and stream converters.
type buildResult struct {
	// store is the resolved store flag (defaults true).
	store                  bool
	storeExplicitlyEnabled bool
	// providerOptionsName is "openai" (or "azure" for the Azure variant).
	providerOptionsName        string
	toolNameMapping            toolNameMapping
	webSearchToolName          string
	isShellProviderExecuted    bool
	approvalRequestToolCallIDs map[string]string
	// hasWebSearchTool indicates a web_search/web_search_preview tool is present.
	hasWebSearchTool bool
	// hasCodeInterpreterTool indicates a code_interpreter tool is present.
	hasCodeInterpreterTool bool
	// hasComputerTool indicates the client-executed computer tool is present.
	hasComputerTool   bool
	logprobsRequested bool
	functionTools     map[string]struct{}
}

// buildParams converts provider.CallOptions into an OpenAI Responses request.
// It returns the request body, accumulated warnings, conversion metadata, and
// an error.
func buildParams(modelID string, opts provider.CallOptions) (responses.ResponseNewParams, []provider.Warning, buildResult, error) {
	return buildParamsWithConfig(modelID, opts, "", true, "detailed")
}

func buildParamsForProvider(modelID string, opts provider.CallOptions, providerOptionsName string) (responses.ResponseNewParams, []provider.Warning, buildResult, error) {
	return buildParamsWithConfig(modelID, opts, providerOptionsName, true, "detailed")
}

func buildParamsWithConfig(modelID string, opts provider.CallOptions, providerOptionsName string, webSearchSourcesIncludeSupported bool, defaultReasoningSummary string) (responses.ResponseNewParams, []provider.Warning, buildResult, error) {
	// The legacy Azure fallback for call options must not change the model identity used by function tools.
	toolOptionsName := providerOptionsName
	if toolOptionsName == "" {
		toolOptionsName = providerName
	}
	if providerOptionsName == "" {
		_, name, err := resolveProviderOptions(opts)
		if err != nil {
			return responses.ResponseNewParams{}, nil, buildResult{}, err
		}
		providerOptionsName = name
	}
	if err := provider.ValidateFileInputs(opts.Prompt); err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, fmt.Errorf("openai: invalid file input: %w", err)
	}
	if err := provider.ValidateTools(opts.Tools); err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}
	var warnings []provider.Warning

	caps := getModelCapabilities(modelID)
	popts, poptsName, err := resolveProviderOptionsForName(opts, providerOptionsName)
	if err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}

	store := true
	if popts.Store != nil {
		store = *popts.Store
	}

	systemMode := resolveSystemMessageMode(popts, caps)
	isReasoning := caps.isReasoningModel
	if popts.ForceReasoning != nil {
		isReasoning = *popts.ForceReasoning
	}

	br := buildResult{
		store:                      store,
		storeExplicitlyEnabled:     popts.Store != nil && *popts.Store,
		providerOptionsName:        poptsName,
		toolNameMapping:            newToolNameMapping(opts.Tools),
		approvalRequestToolCallIDs: approvalRequestToolCallIDMapping(opts.Prompt, poptsName),
	}

	br.functionTools = make(map[string]struct{})
	for _, tool := range opts.Tools {
		if tool.Type == provider.ToolTypeFunction {
			br.functionTools[tool.Name] = struct{}{}
		}
	}

	body := responses.ResponseNewParams{
		Model: shared.ResponsesModel(modelID),
	}

	resolvedEffort, effortWarnings := resolveReasoningEffort(popts.ReasoningEffort, opts.Reasoning, caps.supportedReasoningEfforts)
	warnings = append(warnings, effortWarnings...)

	// Input conversion.
	inputCtx := newInputConversionContext(opts.Tools, br.toolNameMapping, store, poptsName, toolOptionsName, popts.Conversation != "", popts.PreviousResponseID != "")
	inputCtx.additionalTools = newAdditionalToolResolver(opts.Tools, toolOptionsName, popts.AllowedTools, br.toolNameMapping)
	inputCtx.isReasoningModel = isReasoning
	inputCtx.configurationUpdateUnsupportedReason = configurationUpdateUnsupportedReason(caps, popts)
	input, inputWarnings, err := convertInput(opts.Prompt, systemMode, popts, inputCtx)
	if err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}
	warnings = append(warnings, inputWarnings...)
	input, updateWarnings, err := applyConfigurationUpdates(input, modelID, caps, popts)
	if err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}
	warnings = append(warnings, updateWarnings...)
	if popts.CompactionTrigger != nil && *popts.CompactionTrigger {
		input = append(input, responses.ResponseInputItemUnionParam{OfCompactionTrigger: &responses.ResponseInputItemCompactionTriggerParam{}})
	}
	body.Input = responses.ResponseNewParamsInputUnion{OfInputItemList: input}

	restrictSampling := isReasoning && (effectiveReasoningEffort(input, resolvedEffort) != "none" || !caps.supportsNonReasoningParameters)
	restrictLogprobs := restrictSampling && caps.logprobsRequireNonReasoning

	// Scalar params + unsupported-param warnings.
	warnings = append(warnings, applyScalarParams(&body, opts, restrictSampling)...)

	// Structured output.
	formatWarnings, err := applyResponseFormat(&body, opts, popts)
	if err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}
	warnings = append(warnings, formatWarnings...)

	// Tools + tool choice.
	toolWarnings, err := prepareTools(&body, opts, popts, caps, &br, toolOptionsName)
	if err != nil {
		return responses.ResponseNewParams{}, nil, buildResult{}, err
	}
	warnings = append(warnings, toolWarnings...)

	// Provider options -> request body.
	warnings = append(warnings, applyProviderOptions(&body, popts, isReasoning, caps)...)

	// include auto-population + reasoning block.
	warnings = append(warnings, applyIncludeAndReasoning(&body, popts, resolvedEffort, isReasoning, restrictLogprobs, store, webSearchSourcesIncludeSupported, defaultReasoningSummary, &br)...)

	return body, warnings, br, nil
}

var positiveReasoningLevels = [...]string{
	string(provider.ReasoningMinimal), string(provider.ReasoningLow), string(provider.ReasoningMedium),
	string(provider.ReasoningHigh), string(provider.ReasoningXHigh), string(provider.ReasoningMax),
}

func resolveReasoningEffort(override string, reasoning provider.ReasoningEffort, supported []string) (string, []provider.Warning) {
	if override != "" {
		return override, nil
	}
	effort := string(reasoning)
	if reasoning == provider.ReasoningProviderDefault || supported == nil || slices.Contains(supported, effort) {
		return effort, nil
	}

	levels := positiveReasoningLevels[:]
	index := slices.Index(levels, effort)
	var mapped string
	for _, candidate := range slices.Backward(levels[:max(index, 0)]) {
		if slices.Contains(supported, candidate) {
			mapped = candidate
			break
		}
	}
	if mapped == "" {
		for _, candidate := range levels[index+1:] {
			if slices.Contains(supported, candidate) {
				mapped = candidate
				break
			}
		}
	}
	if mapped == "" {
		return "", []provider.Warning{{
			Type: provider.WarnUnsupported, Feature: "reasoning",
			Details: fmt.Sprintf("reasoning %q is not supported by this model.", reasoning),
		}}
	}
	return mapped, []provider.Warning{{
		Type: provider.WarnCompatibility, Feature: "reasoning",
		Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", reasoning, mapped),
	}}
}

func approvalRequestToolCallIDMapping(prompt []provider.Message, providerOptionsName string) map[string]string {
	mapping := map[string]string{}
	for _, msg := range prompt {
		if msg.Role != provider.RoleAssistant {
			continue
		}
		for _, part := range msg.Content {
			switch part.Type {
			case provider.ContentPartTypeToolCall:
				po := openAIPartOptionsFor(part.ProviderOptions, providerOptionsName)
				if po.ApprovalRequestID != "" {
					mapping[po.ApprovalRequestID] = part.ToolCallID
				}
			case provider.ContentPartTypeToolApprovalRequest:
				if part.ApprovalID != "" && part.ToolCallID != "" {
					mapping[part.ApprovalID] = part.ToolCallID
				}
			}
		}
	}
	return mapping
}

// resolveProviderOptions parses the typed OpenAI provider options. The provider
// options name is "openai"; an "azure" fallback is parsed for parity.
func resolveProviderOptions(opts provider.CallOptions) (OpenAIResponsesOptions, string, error) {
	name := providerName
	po, ok, err := provider.ResolveOption[OpenAIResponsesOptions](opts.ProviderOptions, name)
	if err != nil {
		return OpenAIResponsesOptions{}, name, err
	}
	if !ok {
		po, ok, err = provider.ResolveOption[OpenAIResponsesOptions](opts.ProviderOptions, "azure")
		if err != nil {
			return OpenAIResponsesOptions{}, "azure", err
		}
		if ok {
			name = "azure"
		}
	}
	if err := validateOpenAIResponsesOptions(po); err != nil {
		return OpenAIResponsesOptions{}, name, err
	}
	return po, name, nil
}

func resolveProviderOptionsForName(opts provider.CallOptions, name string) (OpenAIResponsesOptions, string, error) {
	if name == "" {
		name = providerName
	}
	po, ok, err := provider.ResolveOption[OpenAIResponsesOptions](opts.ProviderOptions, name)
	if err != nil {
		return OpenAIResponsesOptions{}, name, err
	}
	if !ok && name != providerName {
		po, _, err = provider.ResolveOption[OpenAIResponsesOptions](opts.ProviderOptions, providerName)
		if err != nil {
			return OpenAIResponsesOptions{}, name, err
		}
	}
	if err := validateOpenAIResponsesOptions(po); err != nil {
		return OpenAIResponsesOptions{}, name, err
	}
	return po, name, nil
}

func validateOpenAIResponsesOptions(options OpenAIResponsesOptions) error {
	if len(options.ReasoningSummary) > 0 {
		var summary *string
		if err := json.Unmarshal(options.ReasoningSummary, &summary); err != nil {
			return fmt.Errorf("openai: invalid reasoningSummary: %w", err)
		}
	}
	if options.ReasoningEffortUpdate != "" && !options.ReasoningEffortUpdate.valid() {
		return fmt.Errorf("openai: invalid reasoningEffortUpdate %q", options.ReasoningEffortUpdate)
	}
	switch options.ServiceTier {
	case "", "auto", "flex", "priority", "fast", "default":
		return nil
	default:
		return fmt.Errorf("openai: invalid serviceTier %q", options.ServiceTier)
	}
}

// resolveSystemMessageMode determines how system messages are mapped.
func resolveSystemMessageMode(popts OpenAIResponsesOptions, caps modelCapabilities) string {
	if popts.SystemMessageMode != "" {
		return popts.SystemMessageMode
	}
	isReasoning := caps.isReasoningModel
	if popts.ForceReasoning != nil {
		isReasoning = *popts.ForceReasoning
	}
	if isReasoning {
		return "developer"
	}
	return caps.systemMessageMode
}

// applyScalarParams maps temperature/topP/maxOutputTokens and emits warnings for
// unsupported sampling parameters and, when restrictSampling is set, the
// temperature/topP controls that reasoning models reject.
func applyScalarParams(body *responses.ResponseNewParams, opts provider.CallOptions, restrictSampling bool) []provider.Warning {
	var warnings []provider.Warning

	if opts.TopK != nil {
		warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "topK"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "seed"})
	}
	if opts.PresencePenalty != nil {
		warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "presencePenalty"})
	}
	if opts.FrequencyPenalty != nil {
		warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "frequencyPenalty"})
	}
	if len(opts.StopSequences) > 0 {
		warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "stopSequences"})
	}

	if opts.MaxOutputTokens != nil {
		body.MaxOutputTokens = param.NewOpt(int64(*opts.MaxOutputTokens))
	}

	if opts.Temperature != nil {
		if restrictSampling {
			warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "temperature", Details: "temperature is not supported for reasoning models"})
		} else {
			body.Temperature = param.NewOpt(*opts.Temperature)
		}
	}
	if opts.TopP != nil {
		if restrictSampling {
			warnings = append(warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "topP", Details: "topP is not supported for reasoning models"})
		} else {
			body.TopP = param.NewOpt(*opts.TopP)
		}
	}

	return warnings
}
