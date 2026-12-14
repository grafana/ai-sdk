package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/grafana/ai-sdk/provider"
)

type blockState struct {
	blockType          string
	toolCallID         string
	toolName           string
	toolsetMember      string
	accumulatedInput   string
	providerExecuted   bool
	callerType         string
	callerToolID       string
	codeInput          *codeExecutionInput
	citations          []json.RawMessage
	heldBackText       *strings.Builder
	compactionComplete bool
}

type heldBackTextBlock struct {
	index int64
	state *blockState
}

type mcpToolCallInfo struct {
	ToolName         string
	ProviderMetadata provider.ProviderMetadata
}

type streamAdapter struct {
	blocks                 map[int64]*blockState
	mapping                toolNameMapping
	serverToolCalls        map[string]string
	mcpToolCalls           map[string]mcpToolCallInfo
	usesJsonResponseTool   bool
	isJsonResponseFromTool bool
	heldBackText           []heldBackTextBlock
	usage                  anthropicUsage
	metadataFields         map[string]json.RawMessage
	finishReason           provider.FinishReason
	messageOpen            bool
	activeMessageID        string
	invalidMessageSequence bool

	// markCodeExecutionDynamic marks implicit code_execution calls as
	// dynamic on tool-input-start and tool-call events for tool validation.
	markCodeExecutionDynamic bool

	citationDocuments    []citationDocument
	hasWebSearchResults  bool
	fallbackWebCitations []anthropic.BetaCitationsWebSearchResultLocation
	generateID           func() string
	providerName         string
	responseHeaders      map[string]string
}

type interruptionTracker struct {
	hasOutput      bool
	hasStreamError bool
	lastFinish     *provider.StreamPart
}

func (t *interruptionTracker) observe(part provider.StreamPart) {
	switch part.Type {
	case provider.PartResponseMeta:
		t.hasOutput = false
	case provider.PartFinish:
		t.hasOutput = false
		t.lastFinish = &part
	case provider.PartError:
		t.hasStreamError = true
	case provider.PartTextDelta, provider.PartReasoningDelta, provider.PartToolInputDelta:
		t.hasOutput = t.hasOutput || part.Delta != ""
	case provider.PartToolCall:
		t.hasOutput = true
	}
}

func (t *interruptionTracker) finish() (provider.StreamPart, bool) {
	if !t.hasOutput || t.hasStreamError {
		return provider.StreamPart{}, false
	}
	finish := provider.StreamPart{
		Type:         provider.PartFinish,
		FinishReason: &provider.FinishReason{Unified: provider.FinishReasonInterrupted},
		Usage:        &provider.Usage{},
	}
	if t.lastFinish != nil {
		finish.Usage = t.lastFinish.Usage
		finish.ProviderMetadata = t.lastFinish.ProviderMetadata
	}
	return finish, true
}

func optionalMessageString(value string, present bool) *string {
	if !present {
		return nil
	}
	return &value
}

func blockID(idx int64) string {
	return strconv.FormatInt(idx, 10)
}

func (a *streamAdapter) handleEvent(event anthropic.BetaRawMessageStreamEventUnion, ch chan<- provider.StreamPart) error {
	if a.invalidMessageSequence {
		return nil
	}

	switch e := event.AsAny().(type) {
	case anthropic.BetaRawMessageStartEvent:
		msg := e.Message
		if a.messageOpen {
			if a.activeMessageID == msg.ID {
				return nil
			}
			a.invalidMessageSequence = true
			return fmt.Errorf("received message_start for message %q while message %q is still open", msg.ID, a.activeMessageID)
		}
		a.messageOpen = true
		a.activeMessageID = msg.ID
		if err := a.resetUsage(msg.Usage); err != nil {
			return err
		}
		if err := a.carryMessageStartMetadata(msg.RawJSON()); err != nil {
			return err
		}
		if err := a.resetServiceTier(msg.Usage.RawJSON(), msg.RawJSON()); err != nil {
			return err
		}
		if msg.StopReason != "" {
			a.finishReason = a.mapStopReason(msg.StopReason)
		}
		usage := convertAnthropicUsage(a.usage)
		ch <- provider.StreamPart{
			Type:            provider.PartResponseMeta,
			ResponseID:      msg.ID,
			ModelID:         string(msg.Model),
			Provider:        a.providerName,
			ResponseHeaders: a.responseHeaders,
			Usage:           &usage,
		}

		metadata, err := json.Marshal(struct {
			ID    *string         `json:"id"`
			Model *string         `json:"model"`
			Usage json.RawMessage `json:"usage"`
		}{optionalMessageString(msg.ID, msg.JSON.ID.Valid()), optionalMessageString(string(msg.Model), msg.JSON.Model.Valid()), a.usage.raw})
		if err != nil {
			return fmt.Errorf("marshaling message start metadata: %w", err)
		}
		ch <- provider.StreamPart{Type: provider.PartCustom, Kind: "anthropic.message_start", ProviderMetadata: provider.ProviderMetadata{"anthropic": metadata}}

		for _, block := range msg.Content {
			if block.Type == "mcp_tool_use" {
				if err := a.emitMCPToolUse(block.AsMCPToolUse(), ch); err != nil {
					return err
				}
				continue
			}
			if block.Type != "tool_use" {
				if err := a.emitToolResultBlock(block.Type, block, ch); err != nil {
					return err
				}
				continue
			}
			if err := validateToolsetName(block.JSON.ToolsetName); err != nil {
				return err
			}
			part := provider.GenerateContentPart{ToolName: block.Name, Input: block.Input}
			if err := convertClientToolCall(a.mapping, block.AsToolUse(), &part); err != nil {
				return err
			}
			inputStr := "{}"
			if len(part.Input) != 0 {
				input, err := json.Marshal(part.Input)
				if err != nil {
					return fmt.Errorf("marshaling pre-populated tool input: %w", err)
				}
				inputStr = string(input)
			}
			ch <- provider.StreamPart{
				Type:     provider.PartToolInputStart,
				ID:       block.ID,
				ToolName: part.ToolName,
			}
			ch <- provider.StreamPart{
				Type:  provider.PartToolInputDelta,
				ID:    block.ID,
				Delta: inputStr,
			}
			ch <- provider.StreamPart{
				Type: provider.PartToolInputEnd,
				ID:   block.ID,
			}
			ch <- provider.StreamPart{
				Type:             provider.PartToolCall,
				ToolCallID:       block.ID,
				ToolName:         part.ToolName,
				Input:            inputStr,
				ProviderMetadata: part.ProviderMetadata,
			}
		}

	case anthropic.BetaRawContentBlockStartEvent:
		idx := e.Index
		cb := e.ContentBlock
		if a.usesJsonResponseTool && cb.Type != "fallback" && !isTextOrThinkingBlock(cb.Type) {
			a.heldBackText = nil
		}
		switch cb.Type {
		case "fallback":
			metadata, err := marshalFallbackMetadata(cb.AsFallback())
			if err != nil {
				return err
			}
			ch <- provider.StreamPart{Type: provider.PartCustom, Kind: anthropicFallbackKind, ProviderMetadata: metadata}
		case "text":
			if a.isJsonResponseFromTool {
				return nil
			}
			bs := &blockState{blockType: "text"}
			a.blocks[idx] = bs
			if a.usesJsonResponseTool {
				bs.heldBackText = &strings.Builder{}
				a.heldBackText = append(a.heldBackText, heldBackTextBlock{index: idx, state: bs})
			} else {
				ch <- provider.StreamPart{Type: provider.PartTextStart, ID: blockID(idx)}
			}
		case "thinking":
			a.blocks[idx] = &blockState{blockType: "thinking"}
			ch <- provider.StreamPart{Type: provider.PartReasoningStart, ID: blockID(idx)}
		case "redacted_thinking":
			a.blocks[idx] = &blockState{blockType: "reasoning"}
			metaJSON, err := json.Marshal(map[string]string{"redactedData": cb.Data})
			if err != nil {
				return fmt.Errorf("marshaling redacted thinking metadata: %w", err)
			}
			meta := provider.ProviderMetadata{"anthropic": metaJSON}
			ch <- provider.StreamPart{Type: provider.PartReasoningStart, ID: blockID(idx), ProviderMetadata: meta}
		case "compaction":
			compaction, err := decodeCompactionBlock(cb.RawJSON())
			if err != nil {
				return err
			}
			metadata, err := compaction.metadata()
			if err != nil {
				return err
			}
			complete := compaction.Signature != nil && compaction.Content != ""
			a.blocks[idx] = &blockState{blockType: "text", compactionComplete: complete}
			id := blockID(idx)
			ch <- provider.StreamPart{Type: provider.PartTextStart, ID: id, ProviderMetadata: metadata}
			if complete {
				ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: id, Delta: compaction.Content}
			}
		case "tool_use":
			if err := validateToolsetName(cb.JSON.ToolsetName); err != nil {
				return err
			}
			if a.usesJsonResponseTool && cb.Name == jsonResponseToolName && !cb.JSON.ToolsetName.Valid() {
				a.isJsonResponseFromTool = true
				a.blocks[idx] = &blockState{blockType: "json_response"}
				ch <- provider.StreamPart{Type: provider.PartTextStart, ID: blockID(idx)}
			} else {
				initialInput := serializePrePopulatedInput(cb.Input)
				bs := &blockState{
					blockType:        "tool_use",
					toolCallID:       cb.ID,
					toolName:         cb.Name,
					accumulatedInput: initialInput,
				}
				if cb.JSON.ToolsetName.Valid() {
					name, err := a.mapping.resolveComputerToolsetMember(cb.ToolsetName, cb.Name)
					if err != nil {
						return err
					}
					bs.toolName, bs.toolsetMember = name, cb.Name
					var input map[string]json.RawMessage
					raw := cb.JSON.Input.Raw()
					if raw != "" && (json.Unmarshal([]byte(raw), &input) != nil || input == nil || len(input) != 0) {
						bs.accumulatedInput = raw
					}
				}
				if cb.Caller.Type != "" {
					bs.callerType = cb.Caller.Type
					bs.callerToolID = cb.Caller.ToolID
				}
				a.blocks[idx] = bs
				ch <- provider.StreamPart{
					Type:     provider.PartToolInputStart,
					ID:       cb.ID,
					ToolName: bs.toolName,
				}
			}
		case "server_tool_use":
			wireName := cb.Name
			a.serverToolCalls[cb.ID] = wireName

			providerToolName := wireName
			if wireName == "bash_code_execution" || wireName == "text_editor_code_execution" {
				wireName = "code_execution"
			}

			bs := &blockState{
				blockType:        "tool_use",
				toolCallID:       cb.ID,
				toolName:         wireName,
				providerExecuted: true,
				callerType:       cb.Caller.Type,
				callerToolID:     cb.Caller.ToolID,
			}
			a.blocks[idx] = bs

			startPart := provider.StreamPart{
				Type:             provider.PartToolInputStart,
				ID:               cb.ID,
				ToolName:         a.mapping.toCustomToolName(wireName),
				ProviderExecuted: true,
			}
			// Mirrors upstream anthropic-language-model.ts:1710-1713: when
			// a 20260209 web tool is configured without an explicit
			// code_execution tool, mark implicit code_execution
			// server_tool_use blocks as dynamic on tool-input-start so the
			// tool-validation layer accepts them.
			if a.markCodeExecutionDynamic && wireName == "code_execution" {
				startPart.Dynamic = ptrBool(true)
			}
			ch <- startPart
			if wireName == "code_execution" {
				bs.codeInput = &codeExecutionInput{wireName: providerToolName}
				if input, ok := cb.Input.(map[string]any); ok && len(input) != 0 {
					if delta := bs.codeInput.append(cb.JSON.Input.Raw()); delta != "" {
						ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: bs.toolCallID, Delta: delta}
					}
				}
			} else {
				bs.accumulatedInput = serializePrePopulatedInput(cb.Input)
			}
		case "web_search_tool_result",
			"web_fetch_tool_result",
			"tool_search_tool_result",
			"advisor_tool_result",
			"code_execution_tool_result",
			"bash_code_execution_tool_result",
			"text_editor_code_execution_tool_result",
			"mcp_tool_result":
			if err := a.emitToolResultBlock(cb.Type, cb, ch); err != nil {
				return err
			}
		case "mcp_tool_use":
			if err := a.emitMCPToolUse(cb.AsMCPToolUse(), ch); err != nil {
				return err
			}
		}

	case anthropic.BetaRawContentBlockDeltaEvent:
		idx := e.Index
		bs := a.blocks[idx]
		delta := e.Delta
		if delta.Type == "citations_delta" {
			return a.handleCitationDelta(ch, bs, delta.AsCitationsDelta().Citation)
		}
		if bs == nil || (bs.compactionComplete && (delta.Type == "text_delta" || delta.Type == "compaction_delta")) {
			return nil
		}
		switch delta.Type {
		case "text_delta":
			if bs.heldBackText != nil {
				bs.heldBackText.WriteString(delta.Text)
				return nil
			}
			ch <- provider.StreamPart{
				Type:  provider.PartTextDelta,
				ID:    blockID(idx),
				Delta: delta.Text,
			}
		case "thinking_delta":
			ch <- provider.StreamPart{
				Type:  provider.PartReasoningDelta,
				ID:    blockID(idx),
				Delta: delta.Thinking,
			}
		case "signature_delta":
			if bs.blockType == "thinking" || bs.blockType == "reasoning" {
				metaJSON, err := json.Marshal(map[string]string{"signature": delta.Signature})
				if err != nil {
					return fmt.Errorf("marshaling signature metadata: %w", err)
				}
				meta := provider.ProviderMetadata{"anthropic": metaJSON}
				ch <- provider.StreamPart{
					Type:             provider.PartReasoningDelta,
					ID:               blockID(idx),
					ProviderMetadata: meta,
				}
			}
		case "compaction_delta":
			content, err := decodeCompactionContent(json.RawMessage(delta.JSON.Content.Raw()))
			if err != nil {
				return err
			}
			if content != "" {
				ch <- provider.StreamPart{
					Type:  provider.PartTextDelta,
					ID:    blockID(idx),
					Delta: content,
				}
			}
		case "input_json_delta":
			if bs.blockType == "json_response" {
				if delta.PartialJSON == "" {
					return nil
				}
				ch <- provider.StreamPart{
					Type:  provider.PartTextDelta,
					ID:    blockID(idx),
					Delta: delta.PartialJSON,
				}
			} else {
				partialJSON := delta.PartialJSON
				if bs.codeInput != nil {
					partialJSON = bs.codeInput.append(partialJSON)
				} else {
					bs.accumulatedInput += partialJSON
				}
				if partialJSON == "" || bs.toolsetMember != "" {
					return nil
				}
				ch <- provider.StreamPart{
					Type:  provider.PartToolInputDelta,
					ID:    bs.toolCallID,
					Delta: partialJSON,
				}
			}
		}

	case anthropic.BetaRawContentBlockStopEvent:
		idx := e.Index
		bs := a.blocks[idx]
		if bs == nil {
			return nil
		}
		switch bs.blockType {
		case "text":
			if bs.heldBackText == nil {
				end, err := a.textEnd(idx, bs)
				if err != nil {
					return err
				}
				ch <- end
			}
		case "thinking", "reasoning":
			ch <- provider.StreamPart{Type: provider.PartReasoningEnd, ID: blockID(idx)}
		case "json_response":
			ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: blockID(idx)}
		case "tool_use":
			input := bs.accumulatedInput
			if bs.codeInput != nil {
				var delta string
				delta, input = bs.codeInput.finish()
				if delta != "" {
					ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: bs.toolCallID, Delta: delta}
				}
			} else if input == "" {
				input = "{}"
			}
			var toolsetName string
			if bs.toolsetMember != "" {
				projected, err := computerToolsetInput(bs.toolsetMember, json.RawMessage(input))
				if err != nil {
					return err
				}
				input, toolsetName = string(projected), computerToolsetName
				ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: bs.toolCallID, Delta: input}
			}
			ch <- provider.StreamPart{
				Type: provider.PartToolInputEnd,
				ID:   bs.toolCallID,
			}
			toolName := bs.toolName
			if bs.providerExecuted {
				toolName = a.mapping.toCustomToolName(toolName)
			}
			meta, err := marshalToolCallMetadata(bs.callerType, bs.callerToolID, toolsetName)
			if err != nil {
				return err
			}
			callPart := provider.StreamPart{
				Type:             provider.PartToolCall,
				ToolCallID:       bs.toolCallID,
				ToolName:         toolName,
				Input:            input,
				ProviderExecuted: bs.providerExecuted,
				ProviderMetadata: meta,
			}
			// Mirrors upstream anthropic-language-model.ts:2110-2113: emit
			// dynamic: true on the final tool-call event for an implicit
			// code_execution server_tool_use triggered by a 20260209 web
			// tool.
			if a.markCodeExecutionDynamic && bs.providerExecuted && bs.toolName == "code_execution" {
				callPart.Dynamic = ptrBool(true)
			}
			ch <- callPart
		}
		delete(a.blocks, idx)

	case anthropic.BetaRawMessageDeltaEvent:
		if err := a.updateUsage(e.Usage); err != nil {
			return err
		}
		var envelope struct {
			Delta                map[string]json.RawMessage `json:"delta"`
			InputTransformations json.RawMessage            `json:"input_transformations"`
		}
		if err := json.Unmarshal([]byte(e.RawJSON()), &envelope); err != nil {
			return fmt.Errorf("decoding safeguard delta: %w", err)
		}
		if !isJSONNullOrAbsent(envelope.InputTransformations) {
			if _, err := mapInputTransformations(envelope.InputTransformations); err != nil {
				return err
			}
		}
		a.metadataFields = mergeMessageDeltaMetadata(a.metadataFields, e.RawJSON())
		if value := envelope.Delta["safeguard_results"]; len(value) > 0 && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if _, err := mapSafeguardResults(value); err != nil {
				return err
			}
			a.metadataFields["safeguard_results"] = value
		}
		a.finishReason = a.mapStopReason(e.Delta.StopReason)

	case anthropic.BetaRawMessageStopEvent:
		a.messageOpen = false
		a.activeMessageID = ""
		usage := convertAnthropicUsage(a.usage)
		fr := a.finishReason
		if fr.Unified == "" {
			fr = mapFinishReason("")
		}
		providerMetadata, err := buildAnthropicProviderMetadata(a.metadataFields, a.usage.raw, a.usage.iterationsRaw)
		if err != nil {
			return err
		}
		if !a.hasWebSearchResults {
			for _, citation := range a.fallbackWebCitations {
				source, err := createCitationSource(citation, a.citationDocuments, a.generateID)
				if err != nil {
					return err
				}
				if source != nil {
					ch <- provider.StreamPart{Type: provider.PartSource, Source: source}
				}
			}
		}
		a.fallbackWebCitations = nil
		if !isContinuationStopReason(fr.Raw) && !a.isJsonResponseFromTool {
			for _, block := range a.heldBackText {
				if block.state.heldBackText.Len() == 0 {
					continue
				}
				end, err := a.textEnd(block.index, block.state)
				if err != nil {
					return err
				}
				ch <- provider.StreamPart{Type: provider.PartTextStart, ID: end.ID}
				ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: end.ID, Delta: block.state.heldBackText.String()}
				ch <- end
			}
		}
		a.heldBackText = nil
		ch <- provider.StreamPart{
			Type:             provider.PartFinish,
			FinishReason:     &fr,
			Usage:            &usage,
			ProviderMetadata: providerMetadata,
		}
	}
	return nil
}

func (a *streamAdapter) textEnd(idx int64, bs *blockState) (provider.StreamPart, error) {
	citations, metadata, err := textCitations(bs.citations, a.citationDocuments)
	if err != nil {
		return provider.StreamPart{}, err
	}
	return provider.StreamPart{Type: provider.PartTextEnd, ID: blockID(idx), Citations: citations, ProviderMetadata: metadata}, nil
}

// carryMessageStartMetadata applies what upstream reads from message_start
// into metadata that lives for the whole stream: a non-null container and
// non-null input transformations. Everything else, including a verdict, stays
// until a later delta replaces it.
func (a *streamAdapter) carryMessageStartMetadata(raw string) error {
	if a.metadataFields == nil {
		a.metadataFields = map[string]json.RawMessage{}
	}
	fields := messageMetadataFields(raw)
	if container := fields["container"]; !isJSONNullOrAbsent(container) {
		a.metadataFields["container"] = container
	}
	if transformations := fields["input_transformations"]; !isJSONNullOrAbsent(transformations) {
		if _, err := mapInputTransformations(transformations); err != nil {
			return err
		}
		a.metadataFields["input_transformations"] = transformations
	}
	return nil
}

// resetServiceTier starts each message with the tier its message_start
// reports. A later non-null usage.service_tier in message_delta overrides it
// through the merged usage.
func (a *streamAdapter) resetServiceTier(usageRaw, messageRaw string) error {
	tier, ok := resolveServiceTier(json.RawMessage(usageRaw), messageMetadataFields(messageRaw)["service_tier"])
	if !ok {
		delete(a.metadataFields, "service_tier")
		return nil
	}
	encoded, err := json.Marshal(tier)
	if err != nil {
		return fmt.Errorf("marshaling service tier: %w", err)
	}
	a.metadataFields["service_tier"] = encoded
	return nil
}

func (a *streamAdapter) mapStopReason(reason anthropic.BetaStopReason) provider.FinishReason {
	if a.isJsonResponseFromTool && reason == anthropic.BetaStopReasonToolUse {
		return provider.FinishReason{Unified: provider.FinishReasonStop, Raw: string(reason)}
	}
	return mapFinishReason(reason)
}

type toolResultContentBlock interface {
	AsWebSearchToolResult() anthropic.BetaWebSearchToolResultBlock
	AsWebFetchToolResult() anthropic.BetaWebFetchToolResultBlock
	AsToolSearchToolResult() anthropic.BetaToolSearchToolResultBlock
	AsAdvisorToolResult() anthropic.BetaAdvisorToolResultBlock
	AsCodeExecutionToolResult() anthropic.BetaCodeExecutionToolResultBlock
	AsBashCodeExecutionToolResult() anthropic.BetaBashCodeExecutionToolResultBlock
	AsTextEditorCodeExecutionToolResult() anthropic.BetaTextEditorCodeExecutionToolResultBlock
	AsMCPToolResult() anthropic.BetaMCPToolResultBlock
}

func (a *streamAdapter) emitMCPToolUse(mtu anthropic.BetaMCPToolUseBlock, ch chan<- provider.StreamPart) error {
	inputJSON, err := json.Marshal(mtu.Input)
	if err != nil {
		return fmt.Errorf("marshaling mcp tool use input: %w", err)
	}
	mcpMeta, err := json.Marshal(map[string]string{
		"type":       "mcp-tool-use",
		"serverName": mtu.ServerName,
	})
	if err != nil {
		return fmt.Errorf("marshaling mcp tool use metadata: %w", err)
	}
	meta := provider.ProviderMetadata{"anthropic": mcpMeta}
	a.mcpToolCalls[mtu.ID] = mcpToolCallInfo{
		ToolName:         mtu.Name,
		ProviderMetadata: meta,
	}
	ch <- provider.StreamPart{
		Type:             provider.PartToolCall,
		ToolCallID:       mtu.ID,
		ToolName:         mtu.Name,
		Input:            string(inputJSON),
		ProviderExecuted: true,
		Dynamic:          ptrBool(true),
		ProviderMetadata: meta,
	}
	return nil
}

func (a *streamAdapter) emitToolResultBlock(blockType string, block toolResultContentBlock, ch chan<- provider.StreamPart) error {
	switch blockType {
	case "web_search_tool_result":
		return a.emitWebSearchResult(block.AsWebSearchToolResult(), ch)
	case "web_fetch_tool_result":
		return a.emitWebFetchResult(block.AsWebFetchToolResult(), ch)
	case "tool_search_tool_result":
		return a.emitToolSearchResult(block.AsToolSearchToolResult(), ch)
	case "advisor_tool_result":
		return a.emitAdvisorResult(block.AsAdvisorToolResult(), ch)
	case "code_execution_tool_result":
		return a.emitCodeExecutionResult(block.AsCodeExecutionToolResult(), ch)
	case "bash_code_execution_tool_result":
		a.emitBashCodeExecutionResult(block.AsBashCodeExecutionToolResult(), ch)
	case "text_editor_code_execution_tool_result":
		a.emitTextEditorCodeExecutionResult(block.AsTextEditorCodeExecutionToolResult(), ch)
	case "mcp_tool_result":
		mtr := block.AsMCPToolResult()
		contentJSON := json.RawMessage(mtr.Content.RawJSON())
		info, ok := a.mcpToolCalls[mtr.ToolUseID]
		var toolName string
		var meta provider.ProviderMetadata
		if ok {
			toolName = info.ToolName
			meta = info.ProviderMetadata
		}
		ch <- provider.StreamPart{
			Type:             provider.PartToolResult,
			ToolCallID:       mtr.ToolUseID,
			ToolName:         toolName,
			Result:           contentJSON,
			IsError:          mtr.IsError,
			Dynamic:          ptrBool(true),
			ProviderMetadata: meta,
		}
	}
	return nil
}

func (a *streamAdapter) emitWebSearchResult(block anthropic.BetaWebSearchToolResultBlock, ch chan<- provider.StreamPart) error {
	metadata, err := marshalCallerMetadata(block.Caller.Type, block.Caller.ToolID)
	if err != nil {
		return err
	}
	content := block.Content
	if content.Type == "web_search_tool_result_error" {
		errData, err := marshalToolResultError("web_search_tool_result_error", string(content.ErrorCode))
		if err != nil {
			return fmt.Errorf("marshaling web search error: %w", err)
		}
		ch <- provider.StreamPart{
			Type:             provider.PartToolResult,
			ToolCallID:       block.ToolUseID,
			ToolName:         a.mapping.toCustomToolName("web_search"),
			ProviderMetadata: metadata,
			Result:           errData,
			IsError:          true,
			ProviderExecuted: true,
		}
		return nil
	}

	resultJSON, err := json.Marshal(marshalWebSearchResults(content.OfBetaWebSearchResultBlockArray))
	if err != nil {
		return fmt.Errorf("marshaling web search results: %w", err)
	}
	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("web_search"),
		ProviderMetadata: metadata,
		Result:           resultJSON,
		ProviderExecuted: true,
	}

	for _, result := range content.OfBetaWebSearchResultBlockArray {
		a.hasWebSearchResults = true
		pageAgeMeta, err := json.Marshal(map[string]any{"pageAge": nilIfEmpty(result.PageAge)})
		if err != nil {
			return fmt.Errorf("marshaling web search page age: %w", err)
		}
		ch <- provider.StreamPart{
			Type: provider.PartSource,
			Source: &provider.SourceInfo{
				ID:         a.generateID(),
				SourceType: provider.SourceTypeURL,
				URL:        result.URL,
				Title:      result.Title,
				ProviderMetadata: provider.ProviderMetadata{
					"anthropic": pageAgeMeta,
				},
			},
		}
	}
	return nil
}

func (a *streamAdapter) emitWebFetchResult(block anthropic.BetaWebFetchToolResultBlock, ch chan<- provider.StreamPart) error {
	metadata, err := marshalCallerMetadata(block.Caller.Type, block.Caller.ToolID)
	if err != nil {
		return err
	}
	content := block.Content
	if content.Type == "web_fetch_tool_result_error" {
		errData, err := json.Marshal(map[string]any{
			"type":      "web_fetch_tool_result_error",
			"errorCode": string(content.ErrorCode),
		})
		if err != nil {
			return fmt.Errorf("marshaling web fetch error: %w", err)
		}
		ch <- provider.StreamPart{
			Type:             provider.PartToolResult,
			ToolCallID:       block.ToolUseID,
			ToolName:         a.mapping.toCustomToolName("web_fetch"),
			ProviderMetadata: metadata,
			Result:           errData,
			IsError:          true,
			ProviderExecuted: true,
		}
		return nil
	}

	title := content.Content.Title
	if title == "" {
		title = content.URL
	}
	a.citationDocuments = append(a.citationDocuments, citationDocument{
		title:     title,
		mediaType: content.Content.Source.MediaType,
	})

	resultData, err := json.Marshal(buildWebFetchResultOutput(content))
	if err != nil {
		return fmt.Errorf("marshaling web fetch result: %w", err)
	}

	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("web_fetch"),
		ProviderMetadata: metadata,
		Result:           resultData,
		ProviderExecuted: true,
	}
	return nil
}

func marshalWebSearchResults(results []anthropic.BetaWebSearchResultBlock) []map[string]any {
	out := make([]map[string]any, len(results))
	for i, r := range results {
		out[i] = map[string]any{
			"url":              r.URL,
			"title":            nilIfEmpty(r.Title),
			"pageAge":          nilIfEmpty(r.PageAge),
			"encryptedContent": r.EncryptedContent,
			"type":             string(r.Type),
		}
	}
	return out
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func buildWebFetchResultOutput(content anthropic.BetaWebFetchToolResultBlockContentUnion) map[string]any {
	contentMap := map[string]any{
		"type":  content.Content.Type,
		"title": nilIfEmpty(content.Content.Title),
		"source": map[string]any{
			"type":      content.Content.Source.Type,
			"mediaType": content.Content.Source.MediaType,
			"data":      content.Content.Source.Data,
		},
	}
	if content.Content.Citations.RawJSON() != "" {
		contentMap["citations"] = content.Content.Citations
	}
	return map[string]any{
		"type":        "web_fetch_result",
		"url":         content.URL,
		"retrievedAt": nilIfEmpty(content.RetrievedAt),
		"content":     contentMap,
	}
}

func (a *streamAdapter) emitToolSearchResult(block anthropic.BetaToolSearchToolResultBlock, ch chan<- provider.StreamPart) error {
	providerToolName := resolveToolSearchProviderToolName(a.mapping, a.serverToolCalls, block.ToolUseID)
	content := block.Content
	if content.Type == "tool_search_tool_result_error" {
		errData, err := json.Marshal(map[string]any{
			"type":      "tool_search_tool_result_error",
			"errorCode": string(content.ErrorCode),
		})
		if err != nil {
			return fmt.Errorf("marshaling tool search error: %w", err)
		}
		ch <- provider.StreamPart{
			Type:             provider.PartToolResult,
			ToolCallID:       block.ToolUseID,
			ToolName:         a.mapping.toCustomToolName(providerToolName),
			Result:           errData,
			IsError:          true,
			ProviderExecuted: true,
		}
		return nil
	}

	resultJSON, err := json.Marshal(marshalToolSearchReferences(content.ToolReferences))
	if err != nil {
		return fmt.Errorf("marshaling tool search results: %w", err)
	}
	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName(providerToolName),
		Result:           resultJSON,
		ProviderExecuted: true,
	}
	return nil
}

func marshalToolSearchReferences(refs []anthropic.BetaToolReferenceBlock) []map[string]any {
	out := make([]map[string]any, len(refs))
	for i, r := range refs {
		out[i] = map[string]any{
			"type":     string(r.Type),
			"toolName": r.ToolName,
		}
	}
	return out
}

func (a *streamAdapter) emitAdvisorResult(block anthropic.BetaAdvisorToolResultBlock, ch chan<- provider.StreamPart) error {
	resultJSON, isError, err := marshalAdvisorResult(block.Content)
	if err != nil {
		return err
	}
	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("advisor"),
		Result:           resultJSON,
		IsError:          isError,
		ProviderExecuted: true,
	}
	return nil
}

func (a *streamAdapter) emitCodeExecutionResult(block anthropic.BetaCodeExecutionToolResultBlock, ch chan<- provider.StreamPart) error {
	content := block.Content
	part := provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("code_execution"),
		ProviderExecuted: true,
	}

	switch content.Type {
	case "code_execution_tool_result_error":
		resultJSON, err := json.Marshal(map[string]any{
			"type":      "code_execution_tool_result_error",
			"errorCode": string(content.ErrorCode),
		})
		if err != nil {
			return fmt.Errorf("marshaling code execution error: %w", err)
		}
		part.IsError = true
		part.Result = resultJSON
	case "code_execution_result":
		resultJSON, err := json.Marshal(map[string]any{
			"type":        content.Type,
			"stdout":      content.Stdout,
			"stderr":      content.Stderr,
			"return_code": content.ReturnCode,
			"content":     ensureSlice(content.Content),
		})
		if err != nil {
			return fmt.Errorf("marshaling code execution result: %w", err)
		}
		part.Result = resultJSON
	case "encrypted_code_execution_result":
		resultJSON, err := json.Marshal(map[string]any{
			"type":             content.Type,
			"encrypted_stdout": content.EncryptedStdout,
			"stderr":           content.Stderr,
			"return_code":      content.ReturnCode,
			"content":          ensureSlice(content.Content),
		})
		if err != nil {
			return fmt.Errorf("marshaling encrypted code execution result: %w", err)
		}
		part.Result = resultJSON
	default:
		part.Result = json.RawMessage(content.RawJSON())
	}

	ch <- part
	return nil
}

func (a *streamAdapter) emitBashCodeExecutionResult(block anthropic.BetaBashCodeExecutionToolResultBlock, ch chan<- provider.StreamPart) {
	resultJSON := json.RawMessage(block.Content.RawJSON())
	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("code_execution"),
		Result:           resultJSON,
		ProviderExecuted: true,
	}
}

func (a *streamAdapter) emitTextEditorCodeExecutionResult(block anthropic.BetaTextEditorCodeExecutionToolResultBlock, ch chan<- provider.StreamPart) {
	resultJSON := json.RawMessage(block.Content.RawJSON())
	ch <- provider.StreamPart{
		Type:             provider.PartToolResult,
		ToolCallID:       block.ToolUseID,
		ToolName:         a.mapping.toCustomToolName("code_execution"),
		Result:           resultJSON,
		ProviderExecuted: true,
	}
}

func ensureSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func serializePrePopulatedInput(input any) string {
	if input == nil {
		return ""
	}
	inputMap, ok := input.(map[string]any)
	if !ok || len(inputMap) == 0 {
		return ""
	}
	b, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return string(b)
}

func injectProgrammaticToolCallType(input string) string {
	var parsed map[string]any
	if json.Unmarshal([]byte(input), &parsed) != nil {
		return input
	}
	if _, hasCode := parsed["code"]; !hasCode {
		return input
	}
	if _, hasType := parsed["type"]; hasType {
		return input
	}
	parsed["type"] = "programmatic-tool-call"
	b, err := json.Marshal(parsed)
	if err != nil {
		return input
	}
	return string(b)
}

type webSearchResult struct {
	URL              string  `json:"url"`
	Title            string  `json:"title"`
	PageAge          *string `json:"pageAge"`
	EncryptedContent string  `json:"encryptedContent"`
	Type             string  `json:"type"`
}

type webFetchResult struct {
	URL         string          `json:"url"`
	RetrievedAt *string         `json:"retrievedAt"`
	Content     webFetchContent `json:"content"`
}

type webFetchContent struct {
	Title     *string            `json:"title"`
	Citations *webFetchCitations `json:"citations,omitempty"`
	Source    webFetchSource     `json:"source"`
}

type webFetchCitations struct {
	Enabled bool `json:"enabled"`
}

type webFetchSource struct {
	Type      string `json:"type"`
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
}

func (a *streamAdapter) handleCitationDelta(ch chan<- provider.StreamPart, bs *blockState, citation anthropic.BetaCitationsDeltaCitationUnion) error {
	if bs != nil && bs.blockType == "text" {
		bs.citations = append(bs.citations, json.RawMessage(citation.RawJSON()))
	}
	value := citation.AsAny()
	if web, ok := value.(anthropic.BetaCitationsWebSearchResultLocation); ok {
		a.fallbackWebCitations = append(a.fallbackWebCitations, web)
		return nil
	}
	src, err := createCitationSource(value, a.citationDocuments, a.generateID)
	if err != nil {
		return fmt.Errorf("creating citation source: %w", err)
	}
	if src != nil {
		ch <- provider.StreamPart{Type: provider.PartSource, Source: src}
	}
	return nil
}
