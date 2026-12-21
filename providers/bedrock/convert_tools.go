package bedrock

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

const (
	// jsonResponseToolName is the synthetic tool injected when a non-native
	// structured-output model receives a JSON ResponseFormat. The tool
	// signals to the model "respond by calling json with your structured
	// output". Mirrors upstream behavior.
	jsonResponseToolName = "json"

	// unsupportedWebSearchToolID is the upstream Anthropic web_search tool
	// that Bedrock does not support. We filter it out with a warning.
	unsupportedWebSearchToolID = "anthropic.web_search_20250305"
)

// preparedTools is the output of [prepareTools]: the toolConfig sent in the
// request, an optional additionalTools map (Anthropic provider tools route
// their tool_choice through `additionalModelRequestFields`), the union of
// beta flags needed by selected tools, and any warnings.
type preparedTools struct {
	toolConfig      *toolConfig
	additionalTools map[string]any
	betas           map[string]struct{}
	betaOrder       []string
	warnings        []provider.Warning
}

// prepareTools converts the caller's `tools` and `toolChoice` into Bedrock
// `toolConfig`. Anthropic provider-tool support on Bedrock is limited and
// requires routing the `tool_choice` through `additionalModelRequestFields`
// while still describing the tools in `toolConfig.tools` for validation.
// Non-Anthropic provider tools are reported as unsupported.
func prepareTools(tools []provider.Tool, toolChoice *provider.ToolChoice, modelID string, isAnthropic bool, disableParallelToolUse *bool) (preparedTools, error) {
	res := preparedTools{
		betas: map[string]struct{}{},
	}
	if len(tools) == 0 {
		return res, nil
	}

	rejectsForcedToolChoice := isAnthropic && rejectsForcedToolUse(modelID) && toolChoice != nil &&
		(toolChoice.Type == provider.ToolChoiceRequired || toolChoice.Type == provider.ToolChoiceTool)
	providerToolSelected := func(name string) bool {
		return !rejectsForcedToolChoice || toolChoice.Type != provider.ToolChoiceTool || name == toolChoice.ToolName
	}
	usingAnthropicTools := false
	var unknownProviderTools []provider.Tool

	// Filter out unsupported provider tools and emit warnings.
	supported := make([]provider.Tool, 0, len(tools))
	for _, t := range tools {
		if t.Type == provider.ToolTypeProvider && (t.ID == unsupportedWebSearchToolID || t.ID == "anthropic.web_search_20260318" || t.ID == "anthropic.web_fetch_20260318") {
			res.warnings = append(res.warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: strings.TrimPrefix(t.ID, "anthropic.") + " tool",
				Details: "The " + strings.TrimPrefix(t.ID, "anthropic.") + " tool is not supported on Amazon Bedrock.",
			})
			continue
		}
		if t.Type == provider.ToolTypeProvider && isAnthropic {
			if providerToolSelected(t.Name) {
				usingAnthropicTools = true
			}
			if _, ok := anthropicProviderToolBetas[t.ID]; !ok {
				unknownProviderTools = append(unknownProviderTools, t)
				continue
			}
		}
		supported = append(supported, t)
	}
	if usingAnthropicTools {
		for _, t := range unknownProviderTools {
			res.warnings = append(res.warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "provider-defined tool " + t.ID})
		}
	}
	if rejectsForcedToolChoice && len(supported)+len(unknownProviderTools) > 0 {
		res.warnings = append(res.warnings, forcedToolChoiceWarning(*toolChoice, usingAnthropicTools))
	}
	if usingAnthropicTools {
		for _, t := range unknownProviderTools {
			if providerToolSelected(t.Name) {
				res.warnings = append(res.warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: "tool " + t.ID})
			}
		}
	}
	if len(supported) == 0 {
		return res, nil
	}

	// Models that reject forced tool use get auto, and a named-tool choice
	// sends only that tool. Mirrors upstream amazon-bedrock-prepare-tools.ts
	// (@ai-sdk/amazon-bedrock 5.0.99).
	if rejectsForcedToolChoice {
		if toolChoice.Type == provider.ToolChoiceTool {
			named := supported[:0:0]
			for _, t := range supported {
				if t.Name == toolChoice.ToolName {
					named = append(named, t)
				}
			}
			supported = named
		}
		toolChoice = &provider.ToolChoice{Type: provider.ToolChoiceAuto}
	}

	providerTools := make([]provider.Tool, 0)
	functionTools := make([]provider.Tool, 0)
	for _, t := range supported {
		switch t.Type {
		case provider.ToolTypeProvider:
			providerTools = append(providerTools, t)
		case provider.ToolTypeFunction:
			functionTools = append(functionTools, t)
		}
	}

	tc := &toolConfig{}

	// Anthropic-on-Bedrock provider tools: tool_choice goes through
	// additionalModelRequestFields; the tool itself is described in
	// toolConfig.tools with its inputSchema.
	if isAnthropic && len(providerTools) > 0 {
		for _, t := range providerTools {
			schema, err := providerToolSchema(t.ID)
			if err != nil {
				return res, err
			}
			beta := anthropicProviderToolBetas[t.ID]
			if beta != "" {
				if _, exists := res.betas[beta]; !exists {
					res.betas[beta] = struct{}{}
					res.betaOrder = append(res.betaOrder, beta)
				}
			}
			tc.Tools = append(tc.Tools, toolDefinition{ToolSpec: &toolSpec{
				Name: t.Name, InputSchema: toolInputSchema{JSON: schema},
			}})
		}
	} else {
		for _, t := range providerTools {
			res.warnings = append(res.warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: fmt.Sprintf("tool %s", t.ID),
			})
		}
	}

	namedChoice := toolChoice != nil && toolChoice.Type == provider.ToolChoiceTool
	if isAnthropic && namedChoice && disableParallelToolUse == nil {
		disableParallelToolUse = new(true)
	}
	filteredFunctionTools := functionTools
	if namedChoice && !isAnthropic {
		filteredFunctionTools = filteredFunctionTools[:0]
		for _, t := range functionTools {
			if t.Name == toolChoice.ToolName {
				filteredFunctionTools = append(filteredFunctionTools, t)
			}
		}
	}
	for _, t := range filteredFunctionTools {
		spec := &toolSpec{
			Name:        t.Name,
			InputSchema: toolInputSchema{JSON: jsonOrEmptyObject(t.InputSchema)},
		}
		if desc := strings.TrimSpace(t.Description); desc != "" {
			spec.Description = desc
		}
		if !supportsStrictTools(modelID) {
			if t.Strict != nil && *t.Strict {
				res.warnings = append(res.warnings, provider.Warning{
					Type:    provider.WarnUnsupported,
					Feature: "strict",
					Details: fmt.Sprintf("Tool '%s' has strict: true, but strict mode is not supported by this model on Amazon Bedrock. The strict property will be ignored.", t.Name),
				})
			}
		} else if t.Strict != nil && *t.Strict && !isStrictToolSchemaCompatible(jsonOrEmptyObject(t.InputSchema)) {
			res.warnings = append(res.warnings, provider.Warning{
				Type: provider.WarnUnsupported, Feature: "strict",
				Details: fmt.Sprintf("Tool '%s' has strict: true, but Amazon Bedrock requires every object in a strict tool schema to set additionalProperties: false. The strict property will be ignored.", t.Name),
			})
		} else {
			spec.Strict = t.Strict
		}
		tc.Tools = append(tc.Tools, toolDefinition{ToolSpec: spec})
	}

	// Tool choice translation. For Anthropic-on-Bedrock provider tools the
	// choice rides on additionalModelRequestFields; otherwise it goes into
	// toolConfig.toolChoice.
	if toolChoice != nil || (isAnthropic && disableParallelToolUse != nil && *disableParallelToolUse) {
		if isAnthropic && len(providerTools) > 0 {
			res.additionalTools = map[string]any{}
			choiceType := provider.ToolChoiceAuto
			if toolChoice != nil {
				choiceType = toolChoice.Type
			}
			switch choiceType {
			case provider.ToolChoiceAuto:
				res.additionalTools["tool_choice"] = map[string]any{"type": "auto"}
			case provider.ToolChoiceRequired:
				res.additionalTools["tool_choice"] = map[string]any{"type": "any"}
			case provider.ToolChoiceNone:
				// The pinned provider-tool path retains tool definitions without a choice.
			case provider.ToolChoiceTool:
				res.additionalTools["tool_choice"] = map[string]any{"type": "tool", "name": toolChoice.ToolName}
			}
			if disableParallelToolUse != nil {
				if choice, ok := res.additionalTools["tool_choice"].(map[string]any); ok {
					choice["disable_parallel_tool_use"] = *disableParallelToolUse
				}
			}
		} else if len(tc.Tools) > 0 && toolChoice != nil {
			switch toolChoice.Type {
			case provider.ToolChoiceAuto:
				tc.ToolChoice = &toolChoiceUnion{Auto: &struct{}{}}
			case provider.ToolChoiceRequired:
				tc.ToolChoice = &toolChoiceUnion{Any: &struct{}{}}
			case provider.ToolChoiceNone:
				// Drop tools; Bedrock has no explicit "none" choice marker.
				tc.Tools = nil
				tc.ToolChoice = nil
			case provider.ToolChoiceTool:
				tc.ToolChoice = &toolChoiceUnion{Tool: &toolChoiceSpecificTool{Name: toolChoice.ToolName}}
			}
		}
	}
	if isAnthropic && disableParallelToolUse != nil && *disableParallelToolUse && len(tc.Tools) > 0 && (toolChoice == nil || toolChoice.Type != provider.ToolChoiceNone) {
		choice := map[string]any{"type": "auto", "disable_parallel_tool_use": true}
		if toolChoice != nil {
			switch toolChoice.Type {
			case provider.ToolChoiceRequired:
				choice["type"] = "any"
			case provider.ToolChoiceTool:
				choice["type"] = "tool"
				choice["name"] = toolChoice.ToolName
			}
		}
		res.additionalTools = map[string]any{"tool_choice": choice}
		tc.ToolChoice = nil
	}

	if len(tc.Tools) > 0 || tc.ToolChoice != nil {
		res.toolConfig = tc
	}
	return res, nil
}

func jsonOrEmptyObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return raw
}

// forcedToolChoiceWarning reports a required or named tool choice sent as auto
// to a model that rejects forced tool use.
func forcedToolChoiceWarning(tc provider.ToolChoice, usingAnthropicTools bool) provider.Warning {
	reason := "by this model because it rejects forced tool use"
	if usingAnthropicTools {
		reason = "with this model or thinking configuration"
	}
	details := "toolChoice 'required' is not supported " + reason + ". Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made."
	if tc.Type == provider.ToolChoiceTool {
		details = fmt.Sprintf("toolChoice 'tool' is not supported %s. Only the '%s' tool is sent with 'auto' tool choice. Instruct the model to use the tool in the prompt and verify that a tool call was made.", reason, tc.ToolName)
	}
	return provider.Warning{Type: provider.WarnUnsupported, Feature: "toolChoice", Details: details}
}
