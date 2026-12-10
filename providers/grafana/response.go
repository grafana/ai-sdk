package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/provider"
)

type wirePartMetadata struct {
	Metadata json.RawMessage `json:"providerMetadata"`
}

type wireCustom struct {
	*wirePartMetadata
	Kind *string `json:"kind"`
}

type wireApproval struct {
	*wirePartMetadata
	ApprovalID *string `json:"approvalId"`
	ToolCallID *string `json:"toolCallId"`
}

type wireTool struct {
	*wirePartMetadata
	ToolCallID *string `json:"toolCallId"`
	ToolName   *string `json:"toolName"`
	Dynamic    *bool   `json:"dynamic"`
}

type wireToolCall struct {
	wireTool
	Input            *string `json:"input"`
	ProviderExecuted *bool   `json:"providerExecuted"`
}

func (v *wireToolCall) valid() bool {
	return nonempty(v.ToolCallID) && nonempty(v.ToolName) && v.Input != nil
}

type wireToolResult struct {
	wireTool
	Result      json.RawMessage `json:"result"`
	IsError     *bool           `json:"isError"`
	Preliminary *bool           `json:"preliminary"`
}

func (v *wireToolResult) valid() bool {
	return nonempty(v.ToolCallID) && nonempty(v.ToolName) && len(v.Result) > 0 && string(v.Result) != "null"
}

type wireFinish struct {
	Unified *provider.UnifiedFinishReason `json:"unified"`
	Raw     *string                       `json:"raw"`
}

type wireCompletion struct {
	FinishReason *wireFinish `json:"finishReason"`
	Usage        *wireUsage  `json:"usage"`
}

func (w *wireCompletion) decode() (provider.FinishReason, provider.Usage, error) {
	finish, err := decodeFinish(w.FinishReason)
	if err != nil {
		return provider.FinishReason{}, provider.Usage{}, err
	}
	usage, err := decodeUsage(w.Usage)
	return finish, usage, err
}

type wireUsage struct {
	Raw         json.RawMessage `json:"raw"`
	InputTokens *struct {
		Total      optionalNonNull[int] `json:"total"`
		NoCache    optionalNonNull[int] `json:"noCache"`
		CacheRead  optionalNonNull[int] `json:"cacheRead"`
		CacheWrite optionalNonNull[int] `json:"cacheWrite"`
	} `json:"inputTokens"`
	OutputTokens *struct {
		Total     optionalNonNull[int] `json:"total"`
		Text      optionalNonNull[int] `json:"text"`
		Reasoning optionalNonNull[int] `json:"reasoning"`
	} `json:"outputTokens"`
}

func decodeFinish(value *wireFinish) (provider.FinishReason, error) {
	if value == nil || value.Unified == nil {
		return provider.FinishReason{}, errors.New("grafana: missing finish reason")
	}
	switch *value.Unified {
	case provider.FinishReasonStop, provider.FinishReasonLength, provider.FinishReasonContentFilter, provider.FinishReasonToolCalls, provider.FinishReasonError, provider.FinishReasonInterrupted, provider.FinishReasonOther:
	default:
		return provider.FinishReason{}, errors.New("grafana: invalid finish reason")
	}
	result := provider.FinishReason{Unified: *value.Unified}
	if value.Raw != nil {
		result.Raw = *value.Raw
	}
	return result, nil
}

func decodeUsage(value *wireUsage) (provider.Usage, error) {
	if value == nil || value.InputTokens == nil || value.OutputTokens == nil {
		return provider.Usage{}, errors.New("grafana: missing usage")
	}
	i, o := value.InputTokens, value.OutputTokens
	for _, count := range []optionalNonNull[int]{i.Total, i.NoCache, i.CacheRead, i.CacheWrite, o.Total, o.Text, o.Reasoning} {
		if !count.valid() || !validSafeCounts(count.value) {
			return provider.Usage{}, errors.New("grafana: invalid token count")
		}
	}
	var raw bytes.Buffer
	if len(value.Raw) > 0 && (value.Raw[0] != '{' || json.Compact(&raw, value.Raw) != nil) {
		return provider.Usage{}, errors.New("grafana: invalid raw usage")
	}
	return provider.Usage{
		InputTokens:  provider.InputTokenUsage{Total: i.Total.value, NoCache: i.NoCache.value, CacheRead: i.CacheRead.value, CacheWrite: i.CacheWrite.value},
		OutputTokens: provider.OutputTokenUsage{Total: o.Total.value, Text: o.Text.value, Reasoning: o.Reasoning.value},
		Raw:          raw.Bytes(),
	}, nil
}

func decodeGenerate(body []byte) (*provider.GenerateResult, error) {
	var value struct {
		wirePartMetadata
		wireCompletion
		StructuredOutputText optionalNonNull[string] `json:"structuredOutputText"`
		Content              []json.RawMessage       `json:"content"`
		Warnings             []json.RawMessage       `json:"warnings"`
	}
	if !utf8.Valid(body) || json.Unmarshal(body, &value) != nil {
		return nil, errors.New("grafana: malformed unary result")
	}
	if !value.StructuredOutputText.valid() {
		return nil, errors.New("grafana: invalid structured output text")
	}
	if value.Content == nil {
		return nil, errors.New("grafana: missing content")
	}
	finish, usage, err := value.decode()
	if err != nil {
		return nil, err
	}
	metadata, err := decodeProviderMetadata(value.Metadata)
	if err != nil {
		return nil, err
	}
	content := make([]provider.GenerateContentPart, 0, len(value.Content))
	for _, raw := range value.Content {
		part, err := decodeContent(raw)
		if err != nil {
			return nil, err
		}
		content = append(content, part)
	}
	warnings, err := decodeWarnings(value.Warnings)
	if err != nil {
		return nil, err
	}
	return &provider.GenerateResult{StructuredOutputText: value.StructuredOutputText.value, Content: content, FinishReason: finish, Usage: usage, Warnings: warnings, ProviderMetadata: metadata}, nil
}

func decodeContent(raw []byte) (provider.GenerateContentPart, error) {
	invalid := func() (provider.GenerateContentPart, error) {
		return provider.GenerateContentPart{}, errors.New("grafana: invalid unary content")
	}
	kind, err := decodeType[provider.GenerateContentType](raw)
	if err != nil {
		return invalid()
	}
	part := provider.GenerateContentPart{Type: kind}
	var metadata wirePartMetadata
	switch kind {
	case provider.ContentText:
		value := struct {
			*wirePartMetadata
			Text      *string         `json:"text"`
			Citations json.RawMessage `json:"citations"`
		}{wirePartMetadata: &metadata}
		if json.Unmarshal(raw, &value) != nil || value.Text == nil {
			return invalid()
		}
		citations, err := decodeCitations(value.Citations)
		if err != nil {
			return invalid()
		}
		part.Text, part.Citations = *value.Text, citations
	case provider.ContentReasoning:
		value := struct {
			*wirePartMetadata
			Text *string `json:"text"`
		}{wirePartMetadata: &metadata}
		if json.Unmarshal(raw, &value) != nil || value.Text == nil {
			return invalid()
		}
		part.Text = *value.Text
	case provider.ContentReasoningFile, provider.ContentFile:
		data, mediaType, err := decodeFilePart(raw, &metadata)
		if err != nil {
			return invalid()
		}
		file := provider.Base64DataContent(data.Base64)
		if data.Type == provider.StreamFileDataTypeURL {
			file = provider.URLDataContent(data.URL)
			file.OriginalURL = data.OriginalURL
		}
		part.Data, part.MediaType = &file, mediaType
	case provider.ContentSource:
		source, err := decodeSource(raw)
		if err != nil {
			return invalid()
		}
		part.SourceType, part.ID, part.URL = source.SourceType, source.ID, source.URL
		part.Title, part.Text, part.MediaType, part.Filename = source.Title, source.Title, source.MediaType, source.Filename
		part.ProviderMetadata = source.ProviderMetadata
		return part, nil
	case provider.ContentCustom:
		value := wireCustom{wirePartMetadata: &metadata}
		if json.Unmarshal(raw, &value) != nil || value.Kind == nil {
			return invalid()
		}
		part.Kind = *value.Kind
	case provider.ContentToolApprovalRequest:
		value := wireApproval{wirePartMetadata: &metadata}
		if json.Unmarshal(raw, &value) != nil || !nonempty(value.ApprovalID) || !nonempty(value.ToolCallID) {
			return invalid()
		}
		part.ApprovalID, part.ToolCallID = *value.ApprovalID, *value.ToolCallID
	case provider.ContentToolCall:
		value := wireToolCall{wireTool: wireTool{wirePartMetadata: &metadata}}
		if json.Unmarshal(raw, &value) != nil || !value.valid() {
			return invalid()
		}
		part.ToolCallID, part.ToolName, part.Dynamic = *value.ToolCallID, *value.ToolName, value.Dynamic
		part.Input, part.ProviderExecuted = json.RawMessage(*value.Input), enabled(value.ProviderExecuted)
	case provider.ContentToolResult:
		value := wireToolResult{wireTool: wireTool{wirePartMetadata: &metadata}}
		if json.Unmarshal(raw, &value) != nil || !value.valid() {
			return invalid()
		}
		part.ToolCallID, part.ToolName, part.Dynamic = *value.ToolCallID, *value.ToolName, value.Dynamic
		part.Result, part.IsError, part.Preliminary = value.Result, enabled(value.IsError), value.Preliminary
	default:
		return invalid()
	}
	part.ProviderMetadata, err = decodeProviderMetadata(metadata.Metadata)
	if err != nil {
		return invalid()
	}
	return part, nil
}

func decodeWarnings(raw []json.RawMessage) ([]provider.Warning, error) {
	warnings := make([]provider.Warning, 0, len(raw))
	for _, entry := range raw {
		warning, err := decodeWarning(entry)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, warning)
	}
	return warnings, nil
}

func decodeWarning(raw []byte) (provider.Warning, error) {
	invalid := func() (provider.Warning, error) {
		return provider.Warning{}, errors.New("grafana: invalid warning")
	}
	kind, err := decodeType[provider.WarningType](raw)
	if err != nil {
		return invalid()
	}
	warning := provider.Warning{Type: kind}
	switch kind {
	case provider.WarnUnsupported, provider.WarnCompatibility:
		var value struct {
			Feature *string `json:"feature"`
			Details *string `json:"details"`
		}
		if json.Unmarshal(raw, &value) != nil || value.Feature == nil {
			return invalid()
		}
		warning.Feature = *value.Feature
		if value.Details != nil {
			warning.Details = *value.Details
		}
	case provider.WarnDeprecated:
		var value struct {
			Setting *string `json:"setting"`
			Message *string `json:"message"`
		}
		if json.Unmarshal(raw, &value) != nil || value.Setting == nil || value.Message == nil {
			return invalid()
		}
		warning.Setting, warning.Message = *value.Setting, *value.Message
	case provider.WarnOther:
		var value struct {
			Message *string `json:"message"`
		}
		if json.Unmarshal(raw, &value) != nil || value.Message == nil {
			return invalid()
		}
		warning.Message = *value.Message
	default:
		return invalid()
	}
	return warning, nil
}
