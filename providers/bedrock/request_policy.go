package bedrock

import (
	"bytes"
	"encoding/json"
)

var unsupportedConverseOverride = unsupportedFunctionality("bedrock: native request overrides a protected Converse field")

func (in *converseInput) overridesMappedRequest() bool {
	for key, raw := range in.passthrough {
		switch key {
		case "system", "messages":
			return true
		case "inferenceConfig":
			if in.InferenceConfig != nil || hasNativeValue(raw) {
				return true
			}
		case "toolConfig":
			// MarshalJSON restores the mapped tool config after the overlay.
			if in.ToolConfig != nil {
				continue
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil {
				var tools []json.RawMessage
				_ = json.Unmarshal(fields["tools"], &tools)
				if len(tools) > 0 || hasNativeValue(fields["toolChoice"]) {
					return true
				}
			}
		case "outputConfig":
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil && hasNativeValue(fields["textFormat"]) {
				return true
			}
		case "projectIdentifier":
			var project string
			if json.Unmarshal(raw, &project) == nil && project != "" && project != "default" {
				return true
			}
		}
	}
	return false
}

func hasNativeValue(raw json.RawMessage) bool {
	return len(raw) != 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func additionalRequestFieldOverrides(key string, raw any, mapped, mappedTools map[string]any, mode StructuredOutputMode) bool {
	if _, wins := mappedTools[key]; wins {
		return false
	}
	switch key {
	case "system", "messages", "toolConfig", "tools", "tool_choice", "toolChoice", "response_format", "responseFormat":
		return extendsMappedField(mapped, key, raw)
	case "output_config":
		if mode == StructuredOutputModeJSONTool {
			return false
		}
		fields, _ := raw.(map[string]any)
		if format, present := fields["format"]; present {
			current, _ := mapped[key].(map[string]any)
			return extendsMappedField(current, "format", format)
		}
	}
	return false
}

func extendsMappedField(mapped map[string]any, key string, value any) bool {
	current, exists := mapped[key]
	if !exists {
		return value != nil
	}
	old, oldOK := current.(map[string]any)
	add, addOK := value.(map[string]any)
	if oldOK && addOK {
		for child, val := range add {
			if extendsMappedField(old, child, val) {
				return true
			}
		}
	}
	return false
}
