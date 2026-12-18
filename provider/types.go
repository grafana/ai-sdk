package provider

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ProviderMetadata carries provider-specific metadata as opaque JSON values,
// keyed by provider name (e.g., "anthropic", "google").
type ProviderMetadata map[string]json.RawMessage

// UnifiedFinishReason is the standardized reason why the model stopped generating.
type UnifiedFinishReason string

const (
	FinishReasonStop          UnifiedFinishReason = "stop"
	FinishReasonLength        UnifiedFinishReason = "length"
	FinishReasonContentFilter UnifiedFinishReason = "content-filter"
	FinishReasonToolCalls     UnifiedFinishReason = "tool-calls"
	FinishReasonError         UnifiedFinishReason = "error"
	FinishReasonInterrupted   UnifiedFinishReason = "interrupted"
	FinishReasonOther         UnifiedFinishReason = "other"
)

// FinishReason carries both the standardized (Unified) and provider-native (Raw)
// reason why the model stopped generating.
type FinishReason struct {
	Unified UnifiedFinishReason `json:"unified"`
	Raw     string              `json:"raw,omitempty"`
}

// Usage reports token consumption for a model call.
type Usage struct {
	InputTokens  InputTokenUsage  `json:"inputTokens"`
	OutputTokens OutputTokenUsage `json:"outputTokens"`
	Raw          json.RawMessage  `json:"raw,omitempty"`
}

// InputTokenUsage breaks down input token usage. Total counts every input
// token, so it equals NoCache + CacheRead + CacheWrite when all are reported.
type InputTokenUsage struct {
	Total      *int `json:"total,omitempty"`
	NoCache    *int `json:"noCache,omitempty"`
	CacheRead  *int `json:"cacheRead,omitempty"`
	CacheWrite *int `json:"cacheWrite,omitempty"`
}

// OutputTokenUsage breaks down output token usage.
type OutputTokenUsage struct {
	Total     *int `json:"total,omitempty"`
	Text      *int `json:"text,omitempty"`
	Reasoning *int `json:"reasoning,omitempty"`
}

// ToolChoiceType specifies how the model should select tools.
type ToolChoiceType string

const (
	ToolChoiceAuto     ToolChoiceType = "auto"
	ToolChoiceNone     ToolChoiceType = "none"
	ToolChoiceRequired ToolChoiceType = "required"
	ToolChoiceTool     ToolChoiceType = "tool"
)

// ToolChoice specifies how the model should select tools.
type ToolChoice struct {
	Type     ToolChoiceType `json:"type"`
	ToolName string         `json:"toolName,omitempty"`
}

// WarningType identifies the kind of provider warning.
type WarningType string

const (
	WarnUnsupported   WarningType = "unsupported"
	WarnCompatibility WarningType = "compatibility"
	WarnDeprecated    WarningType = "deprecated"
	WarnOther         WarningType = "other"
)

// Warning reports a provider warning (e.g., unsupported feature).
type Warning struct {
	Type    WarningType `json:"type"`
	Feature string      `json:"feature,omitempty"`
	Setting string      `json:"setting,omitempty"`
	Message string      `json:"message,omitempty"`
	Details string      `json:"details,omitempty"`
}

// ToolInputEncoding identifies how streamed tool-input deltas are encoded.
type ToolInputEncoding string

const (
	// ToolInputEncodingJSON streams partial JSON input. It is the default when unset.
	ToolInputEncodingJSON ToolInputEncoding = "json"
	// ToolInputEncodingText streams raw text input that concatenates into a string.
	ToolInputEncodingText ToolInputEncoding = "text"
)

// ReasoningEffort specifies the reasoning effort level for the model.
type ReasoningEffort string

const (
	ReasoningProviderDefault ReasoningEffort = ""
	ReasoningNone            ReasoningEffort = "none"
	ReasoningMinimal         ReasoningEffort = "minimal"
	ReasoningLow             ReasoningEffort = "low"
	ReasoningMedium          ReasoningEffort = "medium"
	ReasoningHigh            ReasoningEffort = "high"
	ReasoningXHigh           ReasoningEffort = "xhigh"
	ReasoningMax             ReasoningEffort = "max"
)

// ToolResultOutputType identifies the kind of tool result.
type ToolResultOutputType string

const (
	ToolOutputText            ToolResultOutputType = "text"
	ToolOutputJSON            ToolResultOutputType = "json"
	ToolOutputContent         ToolResultOutputType = "content"
	ToolOutputExecutionDenied ToolResultOutputType = "execution-denied"
	ToolOutputErrorText       ToolResultOutputType = "error-text"
	ToolOutputErrorJSON       ToolResultOutputType = "error-json"
)

// ToolResultOutput carries the output of a tool execution. The Type field
// determines which value fields are populated. The Go representation uses
// split Text/JSON/Content/Reason fields while its JSON codec emits and accepts
// upstream's single `value` union. Reason is nil when absent; a pointer to an
// empty string preserves an explicitly supplied empty denial reason.
type ToolResultOutput struct {
	Type            ToolResultOutputType     `json:"type"`
	Text            string                   `json:"text,omitempty"`
	JSON            json.RawMessage          `json:"json,omitempty"`
	Content         []ToolResultContentValue `json:"content,omitempty"`
	Reason          *string                  `json:"reason,omitempty"`
	ProviderOptions ProviderOptions          `json:"providerOptions,omitempty"`
}

// MarshalJSON emits the upstream Vercel AI SDK LanguageModelV4 single-`value`
// tool-result output shape (`{"type":"text","value":...}`,
// `{"type":"json","value":...}`, `{"type":"content","value":[...]}`,
// `{"type":"execution-denied","reason":...}`).
func (t ToolResultOutput) MarshalJSON() ([]byte, error) {
	out := map[string]json.RawMessage{}
	typeB, err := json.Marshal(t.Type)
	if err != nil {
		return nil, err
	}
	out["type"] = typeB
	switch t.Type {
	case ToolOutputText, ToolOutputErrorText:
		b, err := json.Marshal(t.Text)
		if err != nil {
			return nil, err
		}
		out["value"] = b
	case ToolOutputJSON, ToolOutputErrorJSON:
		if len(t.JSON) > 0 {
			out["value"] = t.JSON
		} else {
			out["value"] = json.RawMessage("null")
		}
	case ToolOutputContent:
		b, err := json.Marshal(t.Content)
		if err != nil {
			return nil, err
		}
		out["value"] = b
	case ToolOutputExecutionDenied:
		if t.Reason != nil {
			b, err := json.Marshal(t.Reason)
			if err != nil {
				return nil, err
			}
			out["reason"] = b
		}
	default:
		return nil, fmt.Errorf("provider: unsupported tool-result output type %q", t.Type)
	}
	if len(t.ProviderOptions) > 0 {
		b, err := json.Marshal(t.ProviderOptions)
		if err != nil {
			return nil, err
		}
		out["providerOptions"] = b
	}
	return json.Marshal(out)
}

// UnmarshalJSON decodes the LanguageModelV4 tool-result output union.
func (t *ToolResultOutput) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type            ToolResultOutputType `json:"type"`
		Value           json.RawMessage      `json:"value"`
		Reason          *string              `json:"reason"`
		ProviderOptions ProviderOptions      `json:"providerOptions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	decoded := ToolResultOutput{Type: wire.Type, ProviderOptions: wire.ProviderOptions}
	switch wire.Type {
	case ToolOutputText, ToolOutputErrorText:
		if len(wire.Value) == 0 || string(wire.Value) == "null" {
			return fmt.Errorf("provider: decoding tool-result %q value: value is required", wire.Type)
		}
		if err := json.Unmarshal(wire.Value, &decoded.Text); err != nil {
			return fmt.Errorf("provider: decoding tool-result %q value as string: %w", wire.Type, err)
		}
	case ToolOutputJSON, ToolOutputErrorJSON:
		if len(wire.Value) == 0 {
			return fmt.Errorf("provider: decoding tool-result %q value: value is required", wire.Type)
		}
		decoded.JSON = wire.Value
	case ToolOutputContent:
		if len(wire.Value) == 0 || string(wire.Value) == "null" {
			return errors.New("provider: decoding tool-result content value: value is required")
		}
		if err := json.Unmarshal(wire.Value, &decoded.Content); err != nil {
			return fmt.Errorf("provider: decoding tool-result content value: %w", err)
		}
	case ToolOutputExecutionDenied:
		if len(wire.Value) != 0 {
			return errors.New("provider: execution-denied tool result must not contain value")
		}
		decoded.Reason = wire.Reason
	default:
		return fmt.Errorf("provider: unsupported tool-result output type %q", wire.Type)
	}
	*t = decoded
	return nil
}

// ToolResultContentType identifies the kind of content in a tool result.
type ToolResultContentType string

const (
	ToolContentText   ToolResultContentType = "text"
	ToolContentFile   ToolResultContentType = "file"
	ToolContentCustom ToolResultContentType = "custom"

	ToolContentFileData      ToolResultContentType = "file-data"
	ToolContentFileURL       ToolResultContentType = "file-url"
	ToolContentFileReference ToolResultContentType = "file-reference"
)

// ToolResultContentValue is a single piece of multimodal tool result content.
// File content uses [DataContent], matching the LanguageModelV4 tagged data
// union.
type ToolResultContentValue struct {
	Type            ToolResultContentType `json:"type"`
	Text            string                `json:"text,omitempty"`
	Data            *DataContent          `json:"data,omitempty"`
	MediaType       string                `json:"mediaType,omitempty"`
	Filename        *string               `json:"filename,omitempty"`
	ProviderOptions ProviderOptions       `json:"providerOptions,omitempty"`
}

// MarshalJSON emits the upstream LanguageModelV4 tool-result content union.
func (v ToolResultContentValue) MarshalJSON() ([]byte, error) {
	switch v.Type {
	case ToolContentText:
		return json.Marshal(struct {
			Type            ToolResultContentType `json:"type"`
			Text            string                `json:"text"`
			ProviderOptions ProviderOptions       `json:"providerOptions,omitempty"`
		}{Type: ToolContentText, Text: v.Text, ProviderOptions: v.ProviderOptions})
	case ToolContentFile, ToolContentFileData, ToolContentFileURL, ToolContentFileReference:
		if v.Data == nil {
			return nil, errors.New("provider: tool-result file content data is required")
		}
		if err := v.Data.Validate(); err != nil {
			return nil, fmt.Errorf("provider: validating tool-result file data: %w", err)
		}
		return json.Marshal(struct {
			Type            ToolResultContentType `json:"type"`
			Data            *DataContent          `json:"data"`
			MediaType       string                `json:"mediaType"`
			Filename        *string               `json:"filename,omitempty"`
			ProviderOptions ProviderOptions       `json:"providerOptions,omitempty"`
		}{
			Type:            ToolContentFile,
			Data:            v.Data,
			MediaType:       v.MediaType,
			Filename:        v.Filename,
			ProviderOptions: v.ProviderOptions,
		})
	case ToolContentCustom:
		return json.Marshal(struct {
			Type            ToolResultContentType `json:"type"`
			ProviderOptions ProviderOptions       `json:"providerOptions,omitempty"`
		}{Type: ToolContentCustom, ProviderOptions: v.ProviderOptions})
	default:
		type alias ToolResultContentValue
		return json.Marshal(alias(v))
	}
}

// UnmarshalJSON decodes the LanguageModelV4 tool-result content union.
func (v *ToolResultContentValue) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type            ToolResultContentType `json:"type"`
		Text            *string               `json:"text"`
		Data            json.RawMessage       `json:"data"`
		MediaType       *string               `json:"mediaType"`
		Filename        *string               `json:"filename"`
		ProviderOptions ProviderOptions       `json:"providerOptions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	decoded := ToolResultContentValue{Type: wire.Type, ProviderOptions: wire.ProviderOptions}
	switch wire.Type {
	case ToolContentText:
		if wire.Text == nil {
			return errors.New("provider: tool-result text content text is required")
		}
		decoded.Text = *wire.Text
	case ToolContentFile:
		if len(wire.Data) == 0 || string(wire.Data) == "null" {
			return errors.New("provider: tool-result file content data is required")
		}
		if wire.MediaType == nil {
			return errors.New("provider: tool-result file content mediaType is required")
		}
		var fileData DataContent
		if err := json.Unmarshal(wire.Data, &fileData); err != nil {
			return fmt.Errorf("provider: decoding tool-result file data: %w", err)
		}
		decoded.Data, decoded.MediaType, decoded.Filename = &fileData, *wire.MediaType, wire.Filename
	case ToolContentCustom:
	default:
		return fmt.Errorf("provider: unsupported tool-result content type %q", wire.Type)
	}
	*v = decoded
	return nil
}
