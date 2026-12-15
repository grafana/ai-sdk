package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"

	"github.com/grafana/ai-sdk/provider"
)

const maxSafeInteger = 1<<53 - 1

func buildAnthropicProviderMetadata(fields map[string]json.RawMessage, usageRaw, iterationsRaw json.RawMessage) (provider.ProviderMetadata, error) {
	var usage any = map[string]any{}
	if len(usageRaw) > 0 {
		if err := json.Unmarshal(usageRaw, &usage); err != nil {
			return nil, fmt.Errorf("unmarshaling usage metadata: %w", err)
		}
	}

	metadata := map[string]any{
		"usage":             usage,
		"stopSequence":      rawJSONValue(fields["stop_sequence"]),
		"iterations":        mapUsageIterations(rawJSONValue(iterationsRaw)),
		"container":         mapContainerMetadata(rawJSONValue(fields["container"])),
		"contextManagement": mapContextManagementMetadata(rawJSONValue(fields["context_management"])),
	}
	if serviceTier, ok := resolveServiceTier(usageRaw, fields["service_tier"]); ok {
		metadata["serviceTier"] = serviceTier
	}
	if stopDetails := mapStopDetailsMetadata(rawJSONValue(fields["stop_details"])); stopDetails != nil {
		metadata["stopDetails"] = stopDetails
	}
	if value := fields["safeguard_results"]; len(value) > 0 && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		results, err := mapSafeguardResults(value)
		if err != nil {
			return nil, err
		}
		metadata["safeguardResults"] = results
	}

	if value := fields["input_transformations"]; !isJSONNullOrAbsent(value) {
		transformations, err := mapInputTransformations(value)
		if err != nil {
			return nil, err
		}
		metadata["inputTransformations"] = transformations
	}

	raw, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("marshaling Anthropic provider metadata: %w", err)
	}
	return provider.ProviderMetadata{"anthropic": raw}, nil
}

type safeguardResult struct {
	Type   *string          `json:"type"`
	Status *safeguardStatus `json:"status"`
}

type safeguardStatus struct {
	Type     *string         `json:"type"`
	ToolUses json.RawMessage `json:"tool_uses,omitempty"`
}

type safeguardToolUse struct {
	Type        *string         `json:"type"`
	Outcome     json.RawMessage `json:"outcome,omitempty"`
	Explanation json.RawMessage `json:"explanation,omitempty"`
}

func mapSafeguardResults(raw json.RawMessage) ([]safeguardResult, error) {
	var results []safeguardResult
	if err := json.Unmarshal(raw, &results); err != nil || results == nil {
		return nil, fmt.Errorf("anthropic: invalid safeguard_results array")
	}
	for i := range results {
		result := &results[i]
		if result.Type == nil {
			return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].type", i)
		}
		if result.Status == nil {
			return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].status", i)
		}
		if result.Status.Type == nil {
			return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].status.type", i)
		}
		if len(result.Status.ToolUses) == 0 || bytes.Equal(bytes.TrimSpace(result.Status.ToolUses), []byte("null")) {
			continue
		}
		var uses map[string]safeguardToolUse
		if err := json.Unmarshal(result.Status.ToolUses, &uses); err != nil || uses == nil {
			return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].status.tool_uses", i)
		}
		for _, use := range uses {
			if use.Type == nil {
				return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].status.tool_uses type", i)
			}
			for _, field := range []struct {
				name  string
				value json.RawMessage
			}{
				{"outcome", use.Outcome},
				{"explanation", use.Explanation},
			} {
				if len(field.value) == 0 || bytes.Equal(bytes.TrimSpace(field.value), []byte("null")) {
					continue
				}
				var text string
				if json.Unmarshal(field.value, &text) != nil {
					return nil, fmt.Errorf("anthropic: invalid safeguard_results[%d].status.tool_uses %s", i, field.name)
				}
			}
		}
		filtered, err := json.Marshal(uses)
		if err != nil {
			return nil, fmt.Errorf("anthropic: marshaling safeguard_results[%d].status.tool_uses: %w", i, err)
		}
		result.Status.ToolUses = filtered
	}
	return results, nil
}

type inputTransformation struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// mapInputTransformations projects the input blocks Anthropic transformed
// before inference. Like upstream's schema it requires string type, path and
// reason and drops any other field.
func mapInputTransformations(raw json.RawMessage) ([]inputTransformation, error) {
	var entries []struct {
		Type   *string `json:"type"`
		Path   *string `json:"path"`
		Reason *string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, fmt.Errorf("anthropic: invalid input_transformations array")
	}
	transformations := make([]inputTransformation, 0, len(entries))
	for i, entry := range entries {
		if entry.Type == nil || entry.Path == nil || entry.Reason == nil {
			return nil, fmt.Errorf("anthropic: invalid input_transformations[%d]", i)
		}
		transformations = append(transformations, inputTransformation{Type: *entry.Type, Path: *entry.Path, Reason: *entry.Reason})
	}
	return transformations, nil
}

func isJSONNullOrAbsent(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func usageIterationsField(usageRaw json.RawMessage) json.RawMessage {
	var usage map[string]json.RawMessage
	if json.Unmarshal(usageRaw, &usage) != nil {
		return nil
	}
	return usage["iterations"]
}

// resolveServiceTier returns the applied tier from usage.service_tier, falling
// back to the message's top-level service_tier as compatible providers send it.
func resolveServiceTier(usageRaw, messageTier json.RawMessage) (string, bool) {
	var usage struct {
		ServiceTier *string `json:"service_tier"`
	}
	if json.Unmarshal(usageRaw, &usage) == nil && usage.ServiceTier != nil {
		return *usage.ServiceTier, true
	}
	var tier *string
	if json.Unmarshal(messageTier, &tier) == nil && tier != nil {
		return *tier, true
	}
	return "", false
}

func messageMetadataFields(raw string) map[string]json.RawMessage {
	var message map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &message)
	return message
}

func mergeMessageDeltaMetadata(fields map[string]json.RawMessage, raw string) map[string]json.RawMessage {
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	var event map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &event) != nil {
		return fields
	}
	var delta map[string]json.RawMessage
	if json.Unmarshal(event["delta"], &delta) == nil {
		for _, key := range []string{"stop_sequence", "stop_details", "container"} {
			value, ok := delta[key]
			if !ok {
				value = json.RawMessage("null")
			}
			fields[key] = value
		}
	}
	if value := event["context_management"]; !isJSONNullOrAbsent(value) {
		fields["context_management"] = value
	}
	if value := event["input_transformations"]; !isJSONNullOrAbsent(value) {
		fields["input_transformations"] = value
	}
	return fields
}

func rawJSONValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

func mapUsageIterations(value any) any {
	iterations, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]any, 0, len(iterations))
	for _, value := range iterations {
		iteration, ok := value.(map[string]any)
		if !ok {
			continue
		}
		mapped := map[string]any{
			"type":         iteration["type"],
			"inputTokens":  iteration["input_tokens"],
			"outputTokens": iteration["output_tokens"],
		}
		if model, ok := iteration["model"].(string); ok {
			mapped["model"] = model
		}
		if tokens, ok := nonzeroJSONNumber(iteration["cache_creation_input_tokens"]); ok {
			mapped["cacheCreationInputTokens"] = tokens
		}
		if tokens, ok := nonzeroJSONNumber(iteration["cache_read_input_tokens"]); ok {
			mapped["cacheReadInputTokens"] = tokens
		}
		if cacheCreation := mapIterationCacheCreation(iteration["cache_creation"]); cacheCreation != nil {
			mapped["cacheCreation"] = cacheCreation
		}
		result = append(result, mapped)
	}
	return result
}

func mapIterationCacheCreation(value any) map[string]any {
	breakdown, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	mapped := make(map[string]any, 2)
	nonzero := false
	for _, field := range []struct {
		from string
		to   string
	}{
		{from: "ephemeral_5m_input_tokens", to: "ephemeral5mInputTokens"},
		{from: "ephemeral_1h_input_tokens", to: "ephemeral1hInputTokens"},
	} {
		tokens, present, ok := optionalTokenCount(breakdown[field.from])
		if !ok {
			return nil
		}
		if present {
			mapped[field.to] = tokens
			nonzero = nonzero || tokens != 0
		}
	}
	if !nonzero {
		return nil
	}
	return mapped
}

func optionalTokenCount(value any) (tokens float64, present, ok bool) {
	if value == nil {
		return 0, false, true
	}
	tokens, isNumber := value.(float64)
	if !isNumber || tokens < 0 || tokens > maxSafeInteger || tokens != math.Trunc(tokens) {
		return 0, false, false
	}
	return tokens, true, true
}

func mapStopDetailsMetadata(value any) map[string]any {
	details, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	mapped := map[string]any{"type": details["type"]}
	for _, field := range []struct {
		from string
		to   string
	}{
		{from: "category", to: "category"},
		{from: "explanation", to: "explanation"},
		{from: "recommended_model", to: "recommendedModel"},
	} {
		if value, ok := details[field.from].(string); ok {
			mapped[field.to] = value
		}
	}
	return mapped
}

func mapContainerMetadata(value any) any {
	container, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	mapped := map[string]any{
		"expiresAt": container["expires_at"],
		"id":        container["id"],
		"skills":    nil,
	}
	if skills, ok := container["skills"].([]any); ok {
		mappedSkills := make([]any, 0, len(skills))
		for _, value := range skills {
			skill, ok := value.(map[string]any)
			if !ok {
				continue
			}
			mappedSkills = append(mappedSkills, map[string]any{
				"type":    skill["type"],
				"skillId": skill["skill_id"],
				"version": skill["version"],
			})
		}
		mapped["skills"] = mappedSkills
	}
	return mapped
}

func mapContextManagementMetadata(value any) any {
	contextManagement, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	applied, _ := contextManagement["applied_edits"].([]any)
	mapped := make([]any, 0, len(applied))
	for _, value := range applied {
		edit, ok := value.(map[string]any)
		if !ok {
			continue
		}
		entry := map[string]any{"type": edit["type"]}
		switch edit["type"] {
		case "clear_tool_uses_20250919":
			entry["clearedToolUses"] = edit["cleared_tool_uses"]
			entry["clearedInputTokens"] = edit["cleared_input_tokens"]
		case "clear_thinking_20251015":
			entry["clearedThinkingTurns"] = edit["cleared_thinking_turns"]
			entry["clearedInputTokens"] = edit["cleared_input_tokens"]
		case "compact_20260112":
		default:
			continue
		}
		mapped = append(mapped, entry)
	}
	return map[string]any{"appliedEdits": mapped}
}

func nonzeroJSONNumber(value any) (any, bool) {
	switch value := value.(type) {
	case float64:
		return value, value != 0
	case json.Number:
		return value, value != "0"
	default:
		return nil, false
	}
}
