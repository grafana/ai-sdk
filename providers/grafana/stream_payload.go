package grafana

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/provider"
)

type wireEventID struct {
	*wirePartMetadata
	ID *string `json:"id"`
}

type wireDelta struct {
	wireEventID
	Delta *string `json:"delta"`
}

func validEventID(kind provider.StreamPartType, id *string) bool {
	if !nonempty(id) {
		return false
	}
	switch kind {
	case provider.PartTextStart, provider.PartTextEnd, provider.PartTextDelta:
		return strings.TrimSpace(*id) != ""
	default:
		return true
	}
}

func decodeStreamPart(data []byte) (provider.StreamPart, error) {
	invalid := func() (provider.StreamPart, error) {
		return provider.StreamPart{}, errors.New("grafana: invalid stream part")
	}
	if !utf8.Valid(data) {
		return invalid()
	}
	kind, err := decodeType[provider.StreamPartType](data)
	if err != nil {
		return invalid()
	}
	part := provider.StreamPart{Type: kind}
	var metadata wirePartMetadata
	switch kind {
	case provider.PartReasoningFile, provider.PartFile:
		part.Data, part.MediaType, err = decodeFilePart(data, &metadata)
		if err != nil {
			return invalid()
		}
	case provider.PartSource:
		part.Source, err = decodeSource(data)
		if err != nil {
			return invalid()
		}
	case provider.PartTextStart, provider.PartReasoningStart, provider.PartReasoningEnd, provider.PartToolInputEnd:
		value := wireEventID{wirePartMetadata: &metadata}
		if json.Unmarshal(data, &value) != nil || !validEventID(kind, value.ID) {
			return invalid()
		}
		part.ID = *value.ID
	case provider.PartTextEnd:
		value := struct {
			wireEventID
			Citations json.RawMessage `json:"citations"`
		}{wireEventID: wireEventID{wirePartMetadata: &metadata}}
		if json.Unmarshal(data, &value) != nil || !validEventID(kind, value.ID) {
			return invalid()
		}
		part.ID = *value.ID
		part.Citations, err = decodeCitations(value.Citations)
		if err != nil {
			return invalid()
		}
	case provider.PartTextDelta, provider.PartReasoningDelta, provider.PartToolInputDelta:
		value := wireDelta{wireEventID: wireEventID{wirePartMetadata: &metadata}}
		if json.Unmarshal(data, &value) != nil || !validEventID(kind, value.ID) || value.Delta == nil {
			return invalid()
		}
		part.ID, part.Delta = *value.ID, *value.Delta
	case provider.PartToolInputStart:
		value := struct {
			wireEventID
			ToolName         *string                     `json:"toolName"`
			ProviderExecuted *bool                       `json:"providerExecuted"`
			Dynamic          *bool                       `json:"dynamic"`
			InputEncoding    *provider.ToolInputEncoding `json:"inputEncoding"`
		}{wireEventID: wireEventID{wirePartMetadata: &metadata}}
		if json.Unmarshal(data, &value) != nil || !nonempty(value.ID) || !nonempty(value.ToolName) {
			return invalid()
		}
		if value.InputEncoding != nil {
			if *value.InputEncoding != provider.ToolInputEncodingJSON && *value.InputEncoding != provider.ToolInputEncodingText {
				return invalid()
			}
			part.InputEncoding = *value.InputEncoding
		}
		part.ID, part.ToolName = *value.ID, *value.ToolName
		part.ProviderExecuted, part.Dynamic = enabled(value.ProviderExecuted), value.Dynamic
	case provider.PartToolApprovalRequest:
		value := wireApproval{wirePartMetadata: &metadata}
		if json.Unmarshal(data, &value) != nil || !nonempty(value.ApprovalID) || !nonempty(value.ToolCallID) {
			return invalid()
		}
		part.ApprovalID, part.ToolCallID = *value.ApprovalID, *value.ToolCallID
	case provider.PartToolCall:
		value := wireToolCall{wireTool: wireTool{wirePartMetadata: &metadata}}
		if json.Unmarshal(data, &value) != nil || !value.valid() {
			return invalid()
		}
		part.ToolCallID, part.ToolName, part.Dynamic = *value.ToolCallID, *value.ToolName, value.Dynamic
		part.Input, part.ProviderExecuted = *value.Input, enabled(value.ProviderExecuted)
	case provider.PartToolResult:
		value := wireToolResult{wireTool: wireTool{wirePartMetadata: &metadata}}
		if json.Unmarshal(data, &value) != nil || !value.valid() {
			return invalid()
		}
		part.ToolCallID, part.ToolName, part.Dynamic = *value.ToolCallID, *value.ToolName, value.Dynamic
		part.Result, part.IsError, part.Preliminary = value.Result, enabled(value.IsError), value.Preliminary
	case provider.PartStreamStart:
		var value struct {
			Warnings []json.RawMessage `json:"warnings"`
		}
		if json.Unmarshal(data, &value) != nil || value.Warnings == nil {
			return invalid()
		}
		part.Warnings, err = decodeWarnings(value.Warnings)
		if err != nil {
			return invalid()
		}
	case provider.PartResponseMeta:
		var value struct {
			ID        optionalNonNull[string] `json:"id"`
			ModelID   optionalNonNull[string] `json:"modelId"`
			Timestamp optionalNonNull[string] `json:"timestamp"`
		}
		if json.Unmarshal(data, &value) != nil || !value.ID.valid() || !value.ModelID.valid() || !value.Timestamp.valid() {
			return invalid()
		}
		if value.ID.value != nil {
			part.ResponseID = *value.ID.value
		}
		if value.ModelID.value != nil {
			part.ModelID = *value.ModelID.value
		}
		if value.Timestamp.value != nil {
			if strings.Contains(*value.Timestamp.value, ",") {
				return invalid()
			}
			part.Timestamp, err = time.Parse(time.RFC3339Nano, *value.Timestamp.value)
			if err != nil {
				return invalid()
			}
		}
	case provider.PartCustom:
		value := wireCustom{wirePartMetadata: &metadata}
		if json.Unmarshal(data, &value) != nil || value.Kind == nil {
			return invalid()
		}
		part.Kind = *value.Kind
	case provider.PartFinish:
		value := struct {
			*wirePartMetadata
			wireCompletion
		}{wirePartMetadata: &metadata}
		if json.Unmarshal(data, &value) != nil {
			return invalid()
		}
		finish, usage, err := value.decode()
		if err != nil {
			return invalid()
		}
		part.FinishReason, part.Usage = &finish, &usage
	case provider.PartRaw:
		var value struct {
			RawValue json.RawMessage `json:"rawValue"`
		}
		if json.Unmarshal(data, &value) != nil {
			return invalid()
		}
		part.RawValue = value.RawValue
	case provider.PartError:
		part.APICallError, err = decodeStreamError(data)
		if err != nil {
			return invalid()
		}
	default:
		return invalid()
	}
	part.ProviderMetadata, err = decodeProviderMetadata(metadata.Metadata)
	if err != nil {
		return invalid()
	}
	return part, nil
}
