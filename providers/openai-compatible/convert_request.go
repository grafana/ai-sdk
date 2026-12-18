package openaicompatible

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/grafana/ai-sdk/internal/dataurl"
	"github.com/grafana/ai-sdk/internal/mediatype"
	"github.com/grafana/ai-sdk/internal/toolhistory"
	"github.com/grafana/ai-sdk/provider"
)

func (m *model) buildRequest(opts provider.CallOptions, streaming bool) (map[string]any, []provider.Warning, error) {
	if err := provider.ValidateFileInputs(opts.Prompt); err != nil {
		return nil, nil, fmt.Errorf("openai: invalid file input: %w", err)
	}
	if err := provider.ValidateTools(opts.Tools); err != nil {
		return nil, nil, err
	}
	warnings := deprecatedProviderOptionWarnings(opts.ProviderOptions, m.providerName)

	openAIOpts, err := readOpenAIOptions(opts.ProviderOptions, m.providerName)
	if err != nil {
		return nil, warnings, err
	}

	metadataKey := resolveMetadataKey(opts.ProviderOptions, m.providerName)
	messages, err := m.convertPrompt(opts.Prompt, metadataKey)
	if err != nil {
		return nil, warnings, err
	}

	tools, toolChoice, toolWarnings := prepareTools(opts.Tools, opts.ToolChoice)
	warnings = append(warnings, toolWarnings...)

	body := map[string]any{
		"model":    m.modelID,
		"messages": messages,
	}

	if openAIOpts.User != "" {
		body["user"] = openAIOpts.User
	}
	if opts.MaxOutputTokens != nil {
		body["max_tokens"] = *opts.MaxOutputTokens
	}
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}
	if opts.TopK != nil {
		warnings = append(warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "topK",
			Details: "OpenAI-compatible Chat Completions APIs do not support topK.",
		})
	}
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	if len(opts.StopSequences) > 0 {
		body["stop"] = append([]string{}, opts.StopSequences...)
	}
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}
	if rf, rfWarnings := m.convertResponseFormat(opts.ResponseFormat, openAIOpts); rf != nil {
		body["response_format"] = rf
		warnings = append(warnings, rfWarnings...)
	} else {
		warnings = append(warnings, rfWarnings...)
	}

	effort, hasEffort := resolvedReasoningEffort(opts.Reasoning, openAIOpts)
	if hasEffort {
		body["reasoning_effort"] = effort
	}
	if openAIOpts.TextVerbosity != "" {
		body["verbosity"] = openAIOpts.TextVerbosity
	}

	if len(tools) > 0 {
		body["tools"] = tools
		if toolChoice != nil {
			body["tool_choice"] = toolChoice
		}
	}

	if streaming {
		body["stream"] = true
		if m.includeUsage {
			body["stream_options"] = streamOptions{IncludeUsage: true}
		}
	}

	// Unknown option fields extend the request, but never set a field upstream
	// writes after its spread (see protectedRequestFields). Upstream's later
	// keys win even when their value is undefined, so the field is dropped
	// whether or not this builder sets it. A dropped field is reported, because
	// a dropped tools or tool_choice field changes the answer rather than
	// degrading it, and the body is the only other place a caller could see it.
	skipped := make([]string, 0, len(openAIOpts.extraFields))
	for k, v := range openAIOpts.extraFields {
		if _, protected := protectedRequestFields[k]; protected || (k == "reasoning_effort" && hasEffort) {
			skipped = append(skipped, k)
			continue
		}
		body[k] = v
	}
	sort.Strings(skipped)
	for _, k := range skipped {
		warnings = append(warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "providerOptions." + k,
			Details: "This request field cannot be set through provider options. Use WithRequestTransform to rewrite the request body.",
		})
	}

	if m.transformRequestBody != nil {
		transformed, transformedWarnings, err := m.transformRequestBody(body, warnings)
		if err != nil {
			return nil, warnings, fmt.Errorf("openai: transforming request body: %w", err)
		}
		if transformed == nil {
			return nil, warnings, fmt.Errorf("openai: transforming request body returned nil")
		}
		body = transformed
		warnings = transformedWarnings
	}

	return body, warnings, nil
}

// protectedRequestFields are the body fields a provider option cannot set.
// Matches the registered @ai-sdk/openai-compatible getArgs ordering
// (test/conformance/upstream.yaml): unknown option fields are spread before
// messages, tools and tool_choice, and its
// doStream writes stream and stream_options after that. Upstream's doGenerate
// writes neither stream key, so there a caller's stream and stream_options
// survive; this package also protects verbosity regardless of its typed value.
// Stream fields are dropped on both paths, so an option can never flip
// the transport under a reader expecting the other one.
var protectedRequestFields = map[string]struct{}{
	"verbosity":      {},
	"messages":       {},
	"tools":          {},
	"tool_choice":    {},
	"stream":         {},
	"stream_options": {},
}

func readOpenAIOptions(opts provider.ProviderOptions, providerName string) (OpenAIOptions, error) {
	var result OpenAIOptions
	for _, spec := range openAIOptionKeySpecs(providerName) {
		key := spec.key
		oo, ok, err := provider.ResolveOption[OpenAIOptions](opts, key)
		if err != nil {
			return OpenAIOptions{}, fmt.Errorf("openai: reading provider options %q: %w", key, err)
		}
		if ok {
			if spec.passUnknown {
				extra, err := unknownProviderOptionFields(opts[key])
				if err != nil {
					return OpenAIOptions{}, fmt.Errorf("openai: reading provider option fields %q: %w", key, err)
				}
				if len(extra) > 0 {
					if oo.extraFields == nil {
						oo.extraFields = make(map[string]any, len(extra))
					}
					for k, v := range extra {
						if _, exists := oo.extraFields[k]; !exists {
							oo.extraFields[k] = v
						}
					}
				}
			}
			mergeOpenAIOptions(&result, oo)
		}
	}
	return result, nil
}

type openAIOptionKeySpec struct {
	key         string
	passUnknown bool
}

func openAIOptionKeySpecs(providerName string) []openAIOptionKeySpec {
	name := providerOptionsName(providerName)
	camelName := toCamelCase(name)

	candidates := []openAIOptionKeySpec{
		{key: "openai-compatible"},
		{key: "openaiCompatible"},
		{key: name, passUnknown: true},
		{key: camelName, passUnknown: true},
	}

	specs := make([]openAIOptionKeySpec, 0, len(candidates))
	seen := map[string]int{}
	for _, candidate := range candidates {
		if candidate.key == "" {
			continue
		}
		if idx, ok := seen[candidate.key]; ok {
			specs[idx].passUnknown = specs[idx].passUnknown || candidate.passUnknown
			continue
		}
		seen[candidate.key] = len(specs)
		specs = append(specs, candidate)
	}
	return specs
}

func providerOptionsName(providerName string) string {
	name, _, _ := strings.Cut(providerName, ".")
	return strings.TrimSpace(name)
}

func deprecatedProviderOptionWarnings(opts provider.ProviderOptions, providerName string) []provider.Warning {
	if len(opts) == 0 {
		return nil
	}

	var warnings []provider.Warning
	if _, ok := opts["openai-compatible"]; ok {
		warnings = append(warnings, deprecatedProviderOptionWarning("openai-compatible", "openaiCompatible"))
	}

	rawName := providerOptionsName(providerName)
	camelName := toCamelCase(rawName)
	if rawName != "" && rawName != "openai-compatible" && rawName != camelName {
		if _, ok := opts[rawName]; ok {
			warnings = append(warnings, deprecatedProviderOptionWarning(rawName, camelName))
		}
	}

	return warnings
}

func deprecatedProviderOptionWarning(rawName, camelName string) provider.Warning {
	return provider.Warning{
		Type:    provider.WarnDeprecated,
		Setting: fmt.Sprintf("providerOptions key '%s'", rawName),
		Message: fmt.Sprintf("Use '%s' instead.", camelName),
	}
}

func toCamelCase(s string) string {
	var b strings.Builder
	upperNext := false
	for _, r := range s {
		if r == '-' || r == '_' {
			upperNext = true
			continue
		}
		if upperNext && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		b.WriteRune(r)
		upperNext = false
	}
	return b.String()
}

var openAIOptionFields = map[string]struct{}{
	"user":             {},
	"reasoningEffort":  {},
	"textVerbosity":    {},
	"strictJsonSchema": {},
}

func unknownProviderOptionFields(opt provider.ProviderOption) (map[string]any, error) {
	raw, ok := opt.(provider.RawProviderOption)
	if !ok || len(raw.Raw) == 0 {
		return nil, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw.Raw, &fields); err != nil {
		return nil, err
	}

	out := make(map[string]any)
	for k, rawValue := range fields {
		if _, known := openAIOptionFields[k]; known {
			continue
		}
		var v any
		if err := json.Unmarshal(rawValue, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func mergeOpenAIOptions(dst *OpenAIOptions, src OpenAIOptions) {
	if src.User != "" {
		dst.User = src.User
	}
	if src.ReasoningEffort.kind != effortUnset {
		dst.ReasoningEffort = src.ReasoningEffort
	}
	if src.TextVerbosity != "" {
		dst.TextVerbosity = src.TextVerbosity
	}
	if src.StrictJSONSchema != nil {
		dst.StrictJSONSchema = src.StrictJSONSchema
	}
	if len(src.extraFields) > 0 {
		if dst.extraFields == nil {
			dst.extraFields = make(map[string]any, len(src.extraFields))
		}
		for k, v := range src.extraFields {
			dst.extraFields[k] = v
		}
	}
}

func (m *model) convertPrompt(prompt []provider.Message, metadataKey string) ([]chatMessage, error) {
	providerName := providerOptionsName(m.providerName)
	messages := make([]chatMessage, 0, len(prompt))
	for _, msg := range prompt {
		switch msg.Role {
		case provider.RoleSystem:
			text, err := collectText(msg.Content, "system")
			if err != nil {
				return nil, err
			}
			extra, err := openAICompatibleMetadata(msg.ProviderOptions)
			if err != nil {
				return nil, err
			}
			messages = append(messages, chatMessage{Role: "system", Content: text, ExtraFields: extra})
		case provider.RoleUser:
			converted, extra, err := convertUserContent(msg.Content, msg.ProviderOptions, providerName)
			if err != nil {
				return nil, err
			}
			messages = append(messages, chatMessage{Role: "user", Content: converted, ExtraFields: extra})
		case provider.RoleAssistant:
			converted, err := convertAssistantMessage(msg.Content, msg.ProviderOptions, metadataKey)
			if err != nil {
				return nil, err
			}
			messages = append(messages, converted)
		case provider.RoleTool:
			converted, err := convertToolMessages(msg.Content, providerName, m.supportsMultipartToolContent)
			if err != nil {
				return nil, err
			}
			messages = append(messages, converted...)
		default:
			return nil, fmt.Errorf("openai: unsupported message role %q", msg.Role)
		}
	}
	return messages, nil
}

func collectText(parts []provider.ContentPart, role string) (string, error) {
	var b strings.Builder
	for _, part := range parts {
		if part.Type != provider.ContentPartTypeText {
			return "", fmt.Errorf("openai: %s messages only support text parts, got %q", role, part.Type)
		}
		b.WriteString(part.Text)
	}
	return b.String(), nil
}

func convertUserContent(parts []provider.ContentPart, messageOptions provider.ProviderOptions, providerName string) (any, map[string]json.RawMessage, error) {
	if len(parts) == 1 && parts[0].Type == provider.ContentPartTypeText {
		extra, err := openAICompatibleMetadata(parts[0].ProviderOptions)
		return parts[0].Text, extra, err
	}

	messageExtra, err := openAICompatibleMetadata(messageOptions)
	if err != nil {
		return nil, nil, err
	}

	out := make([]chatContentPart, 0, len(parts))
	for _, part := range parts {
		partExtra, err := openAICompatibleMetadata(part.ProviderOptions)
		if err != nil {
			return nil, nil, err
		}
		switch part.Type {
		case provider.ContentPartTypeText:
			out = append(out, chatContentPart{Type: "text", Text: new(part.Text), ExtraFields: partExtra})
		case provider.ContentPartTypeFile:
			converted, err := convertFileContent(part, providerName, provider.RoleUser)
			if err != nil {
				return nil, nil, err
			}
			converted.ExtraFields = partExtra
			out = append(out, converted)
		default:
			return nil, nil, fmt.Errorf("openai: user messages do not support content part %q", part.Type)
		}
	}
	return out, messageExtra, nil
}

func convertAssistantMessage(parts []provider.ContentPart, messageOptions provider.ProviderOptions, metadataKey string) (chatMessage, error) {
	var text strings.Builder
	var reasoning strings.Builder
	var toolCalls []chatToolCall

	messageExtra, err := openAICompatibleMetadata(messageOptions)
	if err != nil {
		return chatMessage{}, err
	}

	for _, part := range parts {
		switch part.Type {
		case provider.ContentPartTypeText:
			text.WriteString(part.Text)
		case provider.ContentPartTypeReasoning:
			reasoning.WriteString(part.Text)
		case provider.ContentPartTypeToolCall:
			input := strings.TrimSpace(string(part.Input))
			if input == "" {
				input = "{}"
			}
			if !json.Valid([]byte(input)) {
				return chatMessage{}, fmt.Errorf("openai: tool call %q input is not valid JSON", part.ToolCallID)
			}
			toolCall := chatToolCall{
				ID:   part.ToolCallID,
				Type: "function",
				Function: toolCallFunction{
					Name:      part.ToolName,
					Arguments: toolhistory.Arguments(input),
				},
			}
			partExtra, err := openAICompatibleMetadata(part.ProviderOptions)
			if err != nil {
				return chatMessage{}, err
			}
			toolCall.ExtraFields = partExtra
			thoughtSignature, err := googleThoughtSignature(part.ProviderOptions, metadataKey)
			if err != nil {
				return chatMessage{}, err
			}
			if thoughtSignature != "" {
				toolCall.ExtraContent = &extraContent{
					Google: &googleExtraContent{ThoughtSignature: thoughtSignature},
				}
			}
			toolCalls = append(toolCalls, toolCall)
		case provider.ContentPartTypeToolApprovalRequest, provider.ContentPartTypeToolApprovalResponse, provider.ContentPartTypeCustom:
			continue
		default:
			return chatMessage{}, fmt.Errorf("openai: assistant messages do not support content part %q", part.Type)
		}
	}

	content := text.String()
	msg := chatMessage{Role: "assistant", Content: content, ExtraFields: messageExtra}
	if len(toolCalls) > 0 {
		if content == "" {
			var nullContent *string
			msg.Content = nullContent
		}
		msg.ToolCalls = toolCalls
	}
	if reasoning.Len() > 0 {
		msg.ReasoningContent = reasoning.String()
	}
	return msg, nil
}

func openAICompatibleMetadata(opts provider.ProviderOptions) (map[string]json.RawMessage, error) {
	meta, _, err := provider.ResolveOption[map[string]json.RawMessage](opts, "openaiCompatible")
	if err != nil {
		return nil, fmt.Errorf("openai: reading openaiCompatible provider metadata: %w", err)
	}
	return meta, nil
}

type googleOptions struct {
	ThoughtSignature string `json:"thoughtSignature,omitempty"`
}

func googleThoughtSignature(opts provider.ProviderOptions, metadataKey string) (string, error) {
	if metadataKey != "" && metadataKey != "google" {
		configured, err := configuredThoughtSignature(opts[metadataKey])
		if err != nil {
			return "", fmt.Errorf("openai: reading %s provider options: %w", metadataKey, err)
		}
		if configured != nil {
			return *configured, nil
		}
	}
	google, ok, err := provider.ResolveOption[googleOptions](opts, "google")
	if err != nil {
		return "", fmt.Errorf("openai: reading google provider options: %w", err)
	}
	if !ok {
		return "", nil
	}
	return google.ThoughtSignature, nil
}

func configuredThoughtSignature(opt provider.ProviderOption) (*string, error) {
	var raw []byte
	switch opt := opt.(type) {
	case nil:
		return nil, nil
	case provider.RawProviderOption:
		if len(opt.Raw) == 0 {
			return nil, nil
		}
		raw = opt.Raw
	default:
		var err error
		raw, err = json.Marshal(opt)
		if err != nil {
			return nil, err
		}
	}
	var configured struct {
		ThoughtSignature *string `json:"thoughtSignature,omitempty"`
	}
	if err := json.Unmarshal(raw, &configured); err != nil {
		return nil, err
	}
	return configured.ThoughtSignature, nil
}

func convertToolMessages(parts []provider.ContentPart, providerName string, multipart bool) ([]chatMessage, error) {
	messages := make([]chatMessage, 0, len(parts))
	for _, part := range parts {
		if part.Type == provider.ContentPartTypeToolApprovalResponse {
			continue
		}
		if part.Type != provider.ContentPartTypeToolResult {
			return nil, fmt.Errorf("openai: tool messages do not support content part %q", part.Type)
		}
		content, err := convertToolResultOutput(part.Output, providerName, multipart)
		if err != nil {
			return nil, err
		}
		extra, err := openAICompatibleMetadata(part.ProviderOptions)
		if err != nil {
			return nil, err
		}
		messages = append(messages, chatMessage{
			Role:        "tool",
			ToolCallID:  part.ToolCallID,
			Content:     content,
			ExtraFields: extra,
		})
	}
	return messages, nil
}

func convertFileContent(part provider.ContentPart, providerName string, role provider.Role) (chatContentPart, error) {
	if part.Data == nil {
		return chatContentPart{}, fmt.Errorf("openai: file part has no data")
	}
	if err := part.Data.Validate(); err != nil {
		return chatContentPart{}, fmt.Errorf("openai: invalid file part: %w", err)
	}
	if part.Data.IsReference() {
		var reference map[string]string
		if err := json.Unmarshal(part.Data.Reference, &reference); err != nil {
			return chatContentPart{}, fmt.Errorf("openai: decoding file reference: %w", err)
		}
		id, ok := reference[providerName]
		if !ok {
			return chatContentPart{}, fmt.Errorf("openai: no file reference for provider %q", providerName)
		}
		return chatContentPart{Type: "file", File: &filePart{FileID: &id}}, nil
	}
	mt := part.MediaType
	if role == provider.RoleUser {
		var err error
		part, err = normalizeDataURLFilePart(part)
		if err != nil {
			return chatContentPart{}, err
		}
		mt = mediaType(part.MediaType)
	}

	topLevel, _, _ := strings.Cut(mt, "/")
	if role == provider.RoleTool && part.Data.IsText() && topLevel != "text" {
		return chatContentPart{}, fmt.Errorf("openai: inline text file parts are not supported for media type %q", part.MediaType)
	}
	switch topLevel {
	case "image", "video":
		if topLevel == "video" && role != provider.RoleTool {
			return chatContentPart{}, fmt.Errorf("openai: unsupported file media type %q", part.MediaType)
		}
		if !part.Data.IsURL() {
			var err error
			mt, err = resolveFullMediaType(part, mt, role)
			if err != nil {
				return chatContentPart{}, err
			}
		}
		url, err := dataURL(mt, part.Data)
		if err != nil {
			return chatContentPart{}, err
		}
		media := &mediaURLPart{URL: url}
		if topLevel == "video" {
			return chatContentPart{Type: "video_url", VideoURL: media}, nil
		}
		return chatContentPart{Type: "image_url", ImageURL: media}, nil
	case "audio":
		if part.Data.IsURL() {
			return chatContentPart{}, fmt.Errorf("openai: audio file URL parts are not supported")
		}
		resolvedMediaType, err := resolveFullMediaType(part, mt, role)
		if err != nil {
			return chatContentPart{}, err
		}
		format := audioFormat(resolvedMediaType)
		if format == "" {
			return chatContentPart{}, fmt.Errorf("openai: unsupported audio media type %q", resolvedMediaType)
		}
		data, err := base64Data(part.Data)
		if err != nil {
			return chatContentPart{}, err
		}
		return chatContentPart{Type: "input_audio", InputAudio: &inputAudioPart{Data: data, Format: format}}, nil
	case "application":
		if part.Data.IsURL() {
			return chatContentPart{}, fmt.Errorf("openai: PDF file URL parts are not supported")
		}
		resolvedMediaType, err := resolveFullMediaType(part, mt, role)
		if err != nil {
			return chatContentPart{}, err
		}
		if resolvedMediaType != "application/pdf" {
			return chatContentPart{}, fmt.Errorf("openai: unsupported file media type %q", resolvedMediaType)
		}
		data, err := base64Data(part.Data)
		if err != nil {
			return chatContentPart{}, err
		}
		filename := "document.pdf"
		if part.Filename != nil {
			filename = *part.Filename
		}
		return chatContentPart{
			Type: "file",
			File: &filePart{Filename: &filename, FileData: "data:application/pdf;base64," + data},
		}, nil
	case "text":
		text, err := textFileContent(part.Data, role)
		if err != nil {
			return chatContentPart{}, err
		}
		return chatContentPart{Type: "text", Text: &text}, nil
	default:
		return chatContentPart{}, fmt.Errorf("openai: unsupported file media type %q", part.MediaType)
	}
}

func normalizeDataURLFilePart(part provider.ContentPart) (provider.ContentPart, error) {
	if part.Data == nil {
		return part, nil
	}
	rawURL := strings.TrimLeftFunc(part.Data.URL, unicode.IsSpace)
	if !dataurl.HasScheme(rawURL) {
		return part, nil
	}

	parsed, ok := dataurl.Parse(rawURL)
	mediaHeader, _, _ := strings.Cut(parsed.MediaHeader, ";")
	legacyPayload := strings.TrimRightFunc(parsed.Payload, unicode.IsSpace)
	if !ok || mediaHeader == "" || legacyPayload == "" {
		return provider.ContentPart{}, fmt.Errorf("openai: invalid data URL in file part")
	}
	part.MediaType = mediaHeader

	mt := mediaType(mediaHeader)
	topLevel, _, _ := strings.Cut(mt, "/")
	if topLevel == "image" {
		if !isFullMediaType(mt) {
			payload := parsed.Payload
			marked := parsed.IsBase64()
			if marked {
				payload = legacyPayload
			}
			if mediatype.DetectTextPrefix(topLevel, marked, func(limit int) (string, bool) {
				return unescapePayloadPrefix(payload, limit)
			}) == "" {
				return provider.ContentPart{}, undetectedFileMediaType(mediaHeader)
			}
		}
		return part, nil
	}

	data := provider.Base64DataContent(legacyPayload)
	inline := part
	inline.Data = &data
	switch topLevel {
	case "audio":
		if isFullMediaType(mt) && audioFormat(mt) == "" {
			return inline, nil
		}
	case "application":
		if isFullMediaType(mt) && mt != "application/pdf" {
			return inline, nil
		}
	case "text":
	default:
		return part, nil
	}

	if parsed.IsBase64() {
		if payload, err := url.PathUnescape(legacyPayload); err == nil {
			data = provider.Base64DataContent(payload)
		}
	} else {
		payload, err := url.PathUnescape(parsed.Payload)
		if err != nil {
			return provider.ContentPart{}, fmt.Errorf("openai: invalid data URL in file part: %w", err)
		}
		data = provider.BytesDataContent([]byte(payload))
	}
	return inline, nil
}

func unescapePayloadPrefix(payload string, limit int) (string, bool) {
	end := 0
	for n := 0; n < limit && end < len(payload); n++ {
		if payload[end] == '%' && len(payload)-end >= 3 {
			end += 3
		} else {
			end++
		}
	}
	prefix, err := url.PathUnescape(payload[:end])
	if err != nil {
		return "", false
	}
	return prefix, end < len(payload)
}

func mediaType(value string) string {
	mt, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(value))
	}
	return strings.ToLower(mt)
}

func resolveFullMediaType(part provider.ContentPart, mt string, role provider.Role) (string, error) {
	if isFullMediaType(mt) {
		return mt, nil
	}
	if part.Data == nil || part.Data.IsURL() {
		return "", fmt.Errorf("openai: file of media type %q must specify subtype since it is not passed as inline bytes", part.MediaType)
	}
	topLevel, _, _ := strings.Cut(mt, "/")
	var detected string
	if role == provider.RoleTool {
		var err error
		detected, err = sniffToolMediaType(part.Data, topLevel)
		if err != nil {
			return "", err
		}
	} else {
		detected = mediatype.Detect(part.Data.Bytes, part.Data.Base64, topLevel)
	}
	if detected == "" {
		return "", undetectedFileMediaType(part.MediaType)
	}
	return detected, nil
}

func undetectedFileMediaType(mediaType string) error {
	return fmt.Errorf("openai: file of media type %q must specify subtype since it could not be auto-detected", mediaType)
}

func isFullMediaType(value string) bool {
	_, subtype, ok := strings.Cut(value, "/")
	return ok && subtype != "" && subtype != "*"
}

func audioFormat(value string) string {
	switch value {
	case "audio/wav":
		return "wav"
	case "audio/mp3", "audio/mpeg":
		return "mp3"
	default:
		return ""
	}
}

func dataURL(mediaType string, data *provider.DataContent) (string, error) {
	if data.IsURL() {
		return data.URL, nil
	}
	encoded, err := base64Data(data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("data:%s;base64,%s", mediaType, encoded), nil
}

func base64Data(data *provider.DataContent) (string, error) {
	switch {
	case data.Bytes != nil:
		return base64.StdEncoding.EncodeToString(data.Bytes), nil
	case data.IsData():
		return data.Base64, nil
	default:
		return "", fmt.Errorf("openai: expected binary data")
	}
}

func textFileContent(data *provider.DataContent, role provider.Role) (string, error) {
	if role == provider.RoleTool && data.IsData() {
		return decodeToolTextFile(data)
	}
	switch {
	case data.IsText():
		return data.Text, nil
	case data.IsURL():
		return data.URL, nil
	case data.Bytes != nil:
		return string(data.Bytes), nil
	case data.IsData():
		decoded, err := base64.StdEncoding.DecodeString(data.Base64)
		if err != nil {
			return "", fmt.Errorf("openai: decoding text file base64: %w", err)
		}
		return string(decoded), nil
	default:
		return "", fmt.Errorf("openai: expected text file data")
	}
}

func convertToolResultOutput(output *provider.ToolResultOutput, providerName string, multipart bool) (any, error) {
	if output == nil {
		return "null", nil
	}
	switch output.Type {
	case provider.ToolOutputText, provider.ToolOutputErrorText:
		return output.Text, nil
	case provider.ToolOutputExecutionDenied:
		if output.Reason != nil {
			return *output.Reason, nil
		}
		return "Tool call execution denied.", nil
	case provider.ToolOutputJSON, provider.ToolOutputErrorJSON:
		if len(output.JSON) == 0 {
			return "null", nil
		}
		return string(output.JSON), nil
	case provider.ToolOutputContent:
		if multipart {
			return convertMultipartToolContent(output.Content, providerName)
		}
		b, err := json.Marshal(output.Content)
		if err != nil {
			return "", fmt.Errorf("openai: marshaling tool result content: %w", err)
		}
		return string(b), nil
	default:
		return "", fmt.Errorf("openai: unsupported tool result output type %q", output.Type)
	}
}

func convertMultipartToolContent(parts []provider.ToolResultContentValue, providerName string) ([]chatContentPart, error) {
	content := make([]chatContentPart, 0, len(parts))
	for i, part := range parts {
		var converted chatContentPart
		switch part.Type {
		case provider.ToolContentText:
			converted = chatContentPart{Type: "text", Text: new(part.Text)}
		case provider.ToolContentFile, provider.ToolContentFileData, provider.ToolContentFileURL, provider.ToolContentFileReference:
			file := provider.ContentPart{Data: part.Data, MediaType: part.MediaType, Filename: part.Filename}
			var err error
			converted, err = convertFileContent(file, providerName, provider.RoleTool)
			if err != nil {
				return nil, fmt.Errorf("openai: tool content part %d: %w", i, err)
			}
		default:
			return nil, fmt.Errorf("openai: unsupported tool content part %q at index %d", part.Type, i)
		}
		extra, err := openAICompatibleMetadata(part.ProviderOptions)
		if err != nil {
			return nil, err
		}
		converted.ExtraFields = extra
		content = append(content, converted)
	}
	return content, nil
}

func prepareTools(tools []provider.Tool, choice *provider.ToolChoice) ([]chatTool, any, []provider.Warning) {
	if len(tools) == 0 {
		return nil, nil, nil
	}

	var warnings []provider.Warning
	out := make([]chatTool, 0, len(tools))
	for _, tool := range tools {
		if tool.Type == provider.ToolTypeProvider {
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "provider-defined tool " + tool.ID,
			})
			continue
		}
		parameters := tool.InputSchema
		if len(parameters) == 0 {
			parameters = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		strict := tool.Strict
		out = append(out, chatTool{
			Type: "function",
			Function: toolFunction{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  parameters,
				Strict:      strict,
			},
		})
	}

	if len(out) == 0 || choice == nil {
		return out, nil, warnings
	}

	switch choice.Type {
	case provider.ToolChoiceAuto:
		return out, "auto", warnings
	case provider.ToolChoiceNone:
		return out, "none", warnings
	case provider.ToolChoiceRequired:
		return out, "required", warnings
	case provider.ToolChoiceTool:
		return out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": choice.ToolName,
			},
		}, warnings
	default:
		warnings = append(warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "toolChoice",
			Details: fmt.Sprintf("unsupported tool choice %q", choice.Type),
		})
		return out, nil, warnings
	}
}

func (m *model) convertResponseFormat(format *provider.ResponseFormat, opts OpenAIOptions) (*responseFormat, []provider.Warning) {
	if format == nil || format.Type == provider.ResponseFormatText {
		return nil, nil
	}
	if format.Type != provider.ResponseFormatJSON {
		return nil, []provider.Warning{{
			Type:    provider.WarnUnsupported,
			Feature: "responseFormat",
			Details: fmt.Sprintf("unsupported response format %q", format.Type),
		}}
	}

	if len(format.Schema) == 0 {
		return &responseFormat{Type: "json_object"}, nil
	}
	if !m.supportsStructuredOutputs {
		return &responseFormat{Type: "json_object"}, []provider.Warning{{
			Type:    provider.WarnUnsupported,
			Feature: "responseFormat",
			Details: "JSON response format schema is only supported with structuredOutputs",
		}}
	}

	strict := true
	if opts.StrictJSONSchema != nil {
		strict = *opts.StrictJSONSchema
	}
	name := "response"
	if format.Name != nil {
		name = *format.Name
	}
	return &responseFormat{
		Type: "json_schema",
		JSONSchema: &jsonSchemaFormat{
			Name:        name,
			Description: format.Description,
			Schema:      format.Schema,
			Strict:      strict,
		},
	}, nil
}

func resolvedReasoningEffort(reasoning provider.ReasoningEffort, opts OpenAIOptions) (any, bool) {
	switch opts.ReasoningEffort.kind {
	case effortNull:
		return nil, true
	case effortString:
		return opts.ReasoningEffort.text, true
	default:
		return string(reasoning), reasoning != provider.ReasoningProviderDefault
	}
}
