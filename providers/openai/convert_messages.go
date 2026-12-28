package openai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"strings"

	"github.com/grafana/ai-sdk/internal/mediatype"
	"github.com/grafana/ai-sdk/internal/toolhistory"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
)

// convertUserMessage converts a user message to a single input message item.
func convertUserMessage(msg provider.Message, popts OpenAIResponsesOptions, providerOptionsName string) (responses.ResponseInputItemUnionParam, error) {
	var content responses.ResponseInputMessageContentListParam

	for i, part := range msg.Content {
		switch part.Type {
		case provider.ContentPartTypeText:
			content = append(content, inputTextContent(part.Text, promptCacheBreakpoint(part.ProviderOptions, providerOptionsName)))

		case provider.ContentPartTypeFile:
			c, err := convertUserFilePart(part, i, popts, providerOptionsName)
			if err != nil {
				return responses.ResponseInputItemUnionParam{}, err
			}
			if c != nil {
				content = append(content, *c)
			}
		}
	}

	item := responses.ResponseInputItemParamOfInputMessage(content, "user")
	return item, nil
}

// convertUserFilePart converts a file content part to an input_image or
// input_file content param.
func convertUserFilePart(part provider.ContentPart, index int, popts OpenAIResponsesOptions, providerOptionsName string) (*responses.ResponseInputContentUnionParam, error) {
	topLevel := topLevelMediaType(part.MediaType)
	detail := partImageDetail(part, providerOptionsName)

	if part.Data == nil {
		return nil, fmt.Errorf("openai: file part has no data")
	}
	if err := part.Data.Validate(); err != nil {
		return nil, fmt.Errorf("openai: invalid file data: %w", err)
	}
	if part.Data.IsText() {
		return nil, fmt.Errorf("openai: text file parts are not supported")
	}

	if topLevel == "image" {
		img := responses.ResponseInputImageParam{}
		if detail != "" {
			img.Detail = responses.ResponseInputImageDetail(detail)
		}
		switch {
		case part.Data.Reference != nil:
			fileID, err := resolveFileReference(part.Data.Reference, providerOptionsName)
			if err != nil {
				return nil, err
			}
			img.FileID = param.NewOpt(fileID)
		case part.Data.IsURL():
			img.ImageURL = param.NewOpt(part.Data.URL)
		case part.Data.IsData():
			mediaType, err := resolveFullMediaType(part)
			if err != nil {
				return nil, err
			}
			b64 := part.Data.Base64
			if part.Data.Bytes != nil {
				b64 = base64.StdEncoding.EncodeToString(part.Data.Bytes)
			}
			img.ImageURL = param.NewOpt(dataURI(mediaType, b64))
		}
		if breakpoint := promptCacheBreakpoint(part.ProviderOptions, providerOptionsName); breakpoint != nil {
			img.SetExtraFields(map[string]any{"prompt_cache_breakpoint": breakpoint})
		}
		return &responses.ResponseInputContentUnionParam{OfInputImage: &img}, nil
	}

	// Non-image file.
	f := responses.ResponseInputFileParam{}
	switch {
	case part.Data.Reference != nil:
		fileID, err := resolveFileReference(part.Data.Reference, providerOptionsName)
		if err != nil {
			return nil, err
		}
		f.FileID = param.NewOpt(fileID)
	case part.Data.IsURL():
		f.FileURL = param.NewOpt(part.Data.URL)
	case part.Data.IsData():
		mediaType, err := resolveFullMediaType(part)
		if err != nil {
			return nil, err
		}
		if mediaType != "application/pdf" && (popts.PassThroughUnsupportedFiles == nil || !*popts.PassThroughUnsupportedFiles) {
			return nil, fmt.Errorf("openai: file part media type %q is not supported", mediaType)
		}
		b64 := part.Data.Base64
		if b64 == "" {
			b64 = base64.StdEncoding.EncodeToString(part.Data.Bytes)
		}
		filename := fmt.Sprintf("part-%d", index)
		if mediaType == "application/pdf" {
			filename += ".pdf"
		}
		if part.Filename != nil {
			filename = *part.Filename
		}
		f.FileData = param.NewOpt(dataURI(mediaType, b64))
		f.Filename = param.NewOpt(filename)
	}
	if breakpoint := promptCacheBreakpoint(part.ProviderOptions, providerOptionsName); breakpoint != nil {
		f.SetExtraFields(map[string]any{"prompt_cache_breakpoint": breakpoint})
	}
	return &responses.ResponseInputContentUnionParam{OfInputFile: &f}, nil
}

func resolveFileReference(reference json.RawMessage, providerOptionsName string) (string, error) {
	var references map[string]string
	if err := json.Unmarshal(reference, &references); err != nil {
		return "", fmt.Errorf("openai: decoding file provider reference: %w", err)
	}
	fileID, ok := references[providerOptionsName]
	if !ok {
		return "", fmt.Errorf("openai: file reference has no %q provider entry", providerOptionsName)
	}
	return fileID, nil
}

// convertAssistantMessage converts an assistant message to input items.
func convertAssistantMessage(msg provider.Message, ctx inputConversionContext) ([]responses.ResponseInputItemUnionParam, []provider.Warning, error) {
	var items []responses.ResponseInputItemUnionParam
	var warnings []provider.Warning

	hasPrecedingReasoning := false
	emittedTextIDs := make(map[string]bool)
	reasoningByID := make(map[string]*responses.ResponseReasoningItemParam)
	for _, part := range msg.Content {
		switch part.Type {
		case provider.ContentPartTypeText:
			po := ctx.partOptions(part)
			if ctx.hasConversation && po.ItemID != "" {
				continue
			}
			if ctx.store && po.ItemID != "" && (!ctx.isReasoningModel || hasPrecedingReasoning) {
				if !emittedTextIDs[po.ItemID] {
					emittedTextIDs[po.ItemID] = true
					items = append(items, itemReference(po.ItemID))
				}
				continue
			}
			items = append(items, assistantOutputMessage(part.Text, po))

		case provider.ContentPartTypeToolCall:
			if caller := ctx.partOptions(part).Caller; caller != nil && caller.Type == OpenAIToolCallerProgram {
				ctx.programmaticToolCallIDs[part.ToolCallID] = true
			}
			item, err := convertAssistantToolCall(part, ctx)
			if err != nil {
				return nil, nil, err
			}
			if item != nil {
				items = append(items, *item)
			}

		case provider.ContentPartTypeToolResult:
			item, itemWarnings, err := convertAssistantToolResult(part, ctx)
			if err != nil {
				return nil, nil, err
			}
			warnings = append(warnings, itemWarnings...)
			if item != nil {
				items = append(items, *item)
			}

		case provider.ContentPartTypeReasoning:
			hasPrecedingReasoning = true
			po := ctx.partOptions(part)
			if (ctx.hasConversation || ctx.hasPreviousResponseID) && po.ItemID != "" {
				continue
			}
			if po.ItemID == "" {
				if po.ReasoningEncryptedContent == nil {
					warnings = append(warnings, nonOpenAIReasoningWarning)
					continue
				}
				items = append(items, reasoningItem(po.ItemID, po.ReasoningEncryptedContent, part.Text))
				continue
			}
			reasoning, seen := reasoningByID[po.ItemID]
			if ctx.store {
				if !seen {
					reasoningByID[po.ItemID] = nil
					items = append(items, itemReference(po.ItemID))
				}
				continue
			}
			if !seen {
				item := reasoningItem(po.ItemID, po.ReasoningEncryptedContent, part.Text)
				reasoningByID[po.ItemID] = item.OfReasoning
				items = append(items, item)
				continue
			}
			if part.Text == "" {
				warnings = append(warnings, emptyReasoningAppendWarning)
			} else {
				reasoning.Summary = append(reasoning.Summary, responses.ResponseReasoningItemSummaryParam{Text: part.Text})
			}
			if po.ReasoningEncryptedContent != nil {
				reasoning.EncryptedContent = param.NewOpt(*po.ReasoningEncryptedContent)
			}

		case provider.ContentPartTypeCustom:
			if part.Kind != "openai.compaction" {
				continue
			}
			id, encryptedContent, ok := ctx.compactionOptions(part)
			if !ok {
				continue
			}
			if ctx.hasConversation {
				continue
			}
			if ctx.store {
				items = append(items, itemReference(id))
				continue
			}
			items = append(items, compactionItem(id, encryptedContent))
		}
	}

	return items, warnings, nil
}

var nonOpenAIReasoningWarning = provider.Warning{
	Type:    provider.WarnOther,
	Feature: "reasoning",
	Message: "non-OpenAI reasoning parts are not supported and are omitted",
}

var emptyReasoningAppendWarning = provider.Warning{
	Type:    provider.WarnOther,
	Feature: "reasoning",
	Message: "cannot append an empty reasoning part to an existing reasoning sequence; the part is omitted",
}

// compactionOptions reads the compaction item ID and encrypted content from
// the part's options. An item ID is present when supplied as a string, including
// an empty one; absent or null means absent.
func (c inputConversionContext) compactionOptions(part provider.ContentPart) (id string, encryptedContent *string, ok bool) {
	var options struct {
		ItemID           *string `json:"itemId"`
		EncryptedContent *string `json:"encryptedContent"`
	}
	switch option := part.ProviderOptions[c.providerOptionsName].(type) {
	case provider.RawProviderOption:
		if json.Unmarshal(option.Raw, &options) != nil {
			return "", nil, false
		}
	case nil:
		return "", nil, false
	default:
		typed := c.partOptions(part)
		if typed.ItemID != "" {
			options.ItemID = &typed.ItemID
		}
		options.EncryptedContent = typed.EncryptedContent
	}
	if options.ItemID == nil {
		return "", nil, false
	}
	return *options.ItemID, options.EncryptedContent, true
}

// convertToolMessage converts a tool message (results / approval responses) to
// input items.
func convertToolMessage(msg provider.Message, ctx inputConversionContext) ([]responses.ResponseInputItemUnionParam, []provider.Warning, error) {
	var items []responses.ResponseInputItemUnionParam
	var warnings []provider.Warning

	for _, part := range msg.Content {
		switch part.Type {
		case provider.ContentPartTypeToolResult:
			var itemWarnings []provider.Warning
			var err error
			items, itemWarnings, err = appendProviderToolResult(items, part, ctx)
			if err != nil {
				return nil, nil, err
			}
			warnings = append(warnings, itemWarnings...)

		case provider.ContentPartTypeToolApprovalResponse:
			approvalID := part.ApprovalID
			if approvalID == "" {
				approvalID = ctx.partOptions(part).ApprovalID
			}
			if _, processed := ctx.processedApprovalIDs[approvalID]; processed {
				continue
			}
			ctx.processedApprovalIDs[approvalID] = struct{}{}
			if ctx.store && !ctx.hasConversation && !ctx.hasPreviousResponseID {
				items = append(items, itemReference(approvalID))
			}
			approved := part.Approved != nil && *part.Approved
			items = append(items, mcpApprovalResponse(approvalID, approved))
		}
	}

	return items, warnings, nil
}

// serializeToolCallArguments serializes tool-call input, mapping empty/undefined
// input to "{}" to match upstream behavior.
func serializeToolCallArguments(input []byte) string {
	if len(input) == 0 || string(input) == "null" {
		return "{}"
	}
	return toolhistory.Arguments(string(input))
}

// toolResultOutputString renders a tool result output to its string form.
func toolResultOutputString(out *provider.ToolResultOutput, encodeTextAsJSON bool) string {
	if out == nil {
		return ""
	}
	switch out.Type {
	case provider.ToolOutputText:
		if encodeTextAsJSON {
			encoded, _ := json.Marshal(out.Text)
			return string(encoded)
		}
		return out.Text
	case provider.ToolOutputExecutionDenied:
		reason := "Tool call execution denied."
		if out.Reason != nil {
			reason = *out.Reason
		}
		if encodeTextAsJSON {
			encoded, _ := json.Marshal(reason)
			return string(encoded)
		}
		return reason
	case provider.ToolOutputErrorText:
		encoded, _ := marshalToolInput(struct {
			Error string `json:"error"`
		}{Error: out.Text})
		return string(encoded)
	case provider.ToolOutputErrorJSON:
		value := out.JSON
		if len(value) == 0 {
			value = nil
		}
		encoded, err := marshalToolInput(struct {
			Error json.RawMessage `json:"error"`
		}{Error: value})
		if err != nil {
			return toolResultOutputString(&provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: string(value)}, false)
		}
		return string(encoded)
	case provider.ToolOutputJSON:
		return string(out.JSON)
	default:
		if len(out.JSON) > 0 {
			return string(out.JSON)
		}
		return out.Text
	}
}

func dataURI(mediaType, b64 string) string {
	return fmt.Sprintf("data:%s;base64,%s", mediaType, b64)
}

func topLevelMediaType(value string) string {
	before, _, _ := strings.Cut(mediaType(value), "/")
	return before
}

func mediaType(value string) string {
	mt, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(value))
	}
	return strings.ToLower(mt)
}

func resolveFullMediaType(part provider.ContentPart) (string, error) {
	mt := mediaType(part.MediaType)
	if isFullMediaType(mt) {
		return mt, nil
	}
	if part.Data == nil || part.Data.URL != "" {
		return "", fmt.Errorf("openai: file of media type %q must specify subtype since it is not passed as inline bytes", part.MediaType)
	}
	if detected := detectMediaType(part.Data, topLevelMediaType(part.MediaType)); detected != "" {
		return detected, nil
	}
	return "", fmt.Errorf("openai: file of media type %q must specify subtype since it could not be auto-detected", part.MediaType)
}

func isFullMediaType(value string) bool {
	_, subtype, ok := strings.Cut(mediaType(value), "/")
	return ok && subtype != "" && subtype != "*"
}

func detectMediaType(data *provider.DataContent, topLevel string) string {
	return mediatype.Detect(data.Bytes, data.Base64, topLevel)
}

func partImageDetail(part provider.ContentPart, providerOptionsName string) string {
	return openAIPartOptionsFor(part.ProviderOptions, providerOptionsName).ImageDetail
}

func inputTextContent(text string, breakpoint *PromptCacheBreakpoint) responses.ResponseInputContentUnionParam {
	inputText := responses.ResponseInputTextParam{Text: text}
	if breakpoint != nil {
		inputText.SetExtraFields(map[string]any{"prompt_cache_breakpoint": breakpoint})
	}
	return responses.ResponseInputContentUnionParam{OfInputText: &inputText}
}

func promptCacheBreakpoint(opts provider.ProviderOptions, providerOptionsName string) *PromptCacheBreakpoint {
	po := openAIPartOptionsFor(opts, providerOptionsName)
	return po.PromptCacheBreakpoint
}

type ignoredPartOption struct{}

func (*ignoredPartOption) UnmarshalJSON([]byte) error { return nil }

// openAIPartOptionsFor returns the part options under providerOptionsName. As
// upstream does, Azure falls back to the openai key for promptCacheBreakpoint
// only.
func openAIPartOptionsFor(opts provider.ProviderOptions, providerOptionsName string) OpenAIPartOptions {
	po := namespacedPartOptions(opts, providerOptionsName)
	if providerOptionsName == "azure" && po.PromptCacheBreakpoint == nil {
		po.PromptCacheBreakpoint = namespacedPartOptions(opts, "openai").PromptCacheBreakpoint
	}
	return po
}

func namespacedPartOptions(opts provider.ProviderOptions, providerOptionsName string) OpenAIPartOptions {
	if raw, ok := opts[providerOptionsName].(provider.RawProviderOption); ok {
		var po OpenAIPartOptions
		// Additional tools are validated only on the paths that replay them.
		view := struct {
			*OpenAIPartOptions
			AdditionalTools ignoredPartOption `json:"additionalTools"`
		}{OpenAIPartOptions: &po}
		if err := json.Unmarshal(raw.Raw, &view); err != nil {
			return OpenAIPartOptions{}
		}
		return po
	}
	po, ok, err := provider.ResolveOption[OpenAIPartOptions](opts, providerOptionsName)
	if err != nil || !ok {
		return OpenAIPartOptions{}
	}
	return po
}
