package openai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/responses"
)

// ongoingToolCall tracks per-output-index tool call state during streaming.
type ongoingToolCall struct {
	toolName          string
	toolCallID        string
	containerID       string
	codeInputDone     bool
	codeHasDelta      bool
	toolCallEmitted   bool
	applyPatchHasDiff bool
	applyPatchDone    bool
	suppressInput     bool
	bufferedDeltas    []string
	async             *bool
}

func asyncFromDone(value bool, present bool, ongoing *ongoingToolCall) *bool {
	if present {
		return &value
	}
	if ongoing != nil {
		return ongoing.async
	}
	return nil
}

type reasoningSummaryState string

const (
	reasoningSummaryActive      reasoningSummaryState = "active"
	reasoningSummaryCanConclude reasoningSummaryState = "can-conclude"
	reasoningSummaryConcluded   reasoningSummaryState = "concluded"
)

type activeReasoningState struct {
	encryptedContent string
	summaryParts     map[int64]reasoningSummaryState
}

func sortedReasoningSummaryIndices(summaryParts map[int64]reasoningSummaryState) []int64 {
	indices := make([]int64, 0, len(summaryParts))
	for index := range summaryParts {
		indices = append(indices, index)
	}
	slices.Sort(indices)
	return indices
}

// streamAdapter holds mutable per-stream state and converts Responses SSE
// events into provider.StreamParts.
type streamAdapter struct {
	warnings            []provider.Warning
	br                  buildResult
	requestBody         responses.ResponseNewParams
	response            *http.Response
	responseHeaders     map[string]string
	generateID          func() string
	providerOptionsName string // response-metadata namespace consumed on later calls
	providerIdentity    string // model identity used for response attribution

	startEmitted           bool
	encounteredStreamError bool
	finishDisposition      provider.StreamDisposition
	finishResponse         *responses.Response
	finishReason           provider.FinishReason
	outputConversionFailed bool

	ongoingToolCalls          map[int64]*ongoingToolCall
	ongoingAnnotations        []json.RawMessage
	ongoingCitations          []provider.Citation
	fallbackAnnotations       []responses.ResponseOutputTextAnnotationUnion
	hasWebSearchSources       bool
	hasFileSearchResults      bool
	retrievedFileIDs          map[string]bool
	logprobs                  [][]responseLogprob
	activeReasoning           map[string]*activeReasoningState
	activeOutputItemIDs       map[int64]string
	hasFunctionCall           bool
	hasRefusal                bool
	responseID                string
	activeMessagePhase        string
	hostedToolSearchCallIDs   []string
	streamApprovalToolCallIDs map[string]string
}

// newStreamAdapter constructs a streamAdapter with initialized maps.
func newStreamAdapter(warnings []provider.Warning, br buildResult, requestBody responses.ResponseNewParams, response *http.Response, generateID func() string, providerIdentity string) *streamAdapter {
	providerOptionsName := br.providerOptionsName
	if providerOptionsName == "" {
		providerOptionsName = providerIdentity
	}
	var responseHeaders map[string]string
	if response != nil {
		responseHeaders = flattenHeaders(response.Header)
	}
	return &streamAdapter{
		warnings:                  warnings,
		br:                        br,
		requestBody:               requestBody,
		response:                  response,
		responseHeaders:           responseHeaders,
		generateID:                generateID,
		finishReason:              provider.FinishReason{Unified: provider.FinishReasonInterrupted},
		providerOptionsName:       providerOptionsName,
		providerIdentity:          providerIdentity,
		retrievedFileIDs:          make(map[string]bool),
		ongoingToolCalls:          make(map[int64]*ongoingToolCall),
		activeReasoning:           make(map[string]*activeReasoningState),
		activeOutputItemIDs:       make(map[int64]string),
		streamApprovalToolCallIDs: make(map[string]string),
	}
}

// handleEvent dispatches a single Responses stream event to provider.StreamParts.
func (a *streamAdapter) handleEvent(event responses.ResponseStreamEventUnion, ch chan<- provider.StreamPart) {
	if !a.startEmitted {
		a.startEmitted = true
		ch <- provider.StreamPart{Type: provider.PartStreamStart, Warnings: a.warnings}
	}

	switch e := event.AsAny().(type) {
	case responses.ResponseCreatedEvent:
		a.responseID = e.Response.ID
		ch <- provider.StreamPart{
			Type:            provider.PartResponseMeta,
			ResponseID:      e.Response.ID,
			ModelID:         e.Response.Model,
			Provider:        a.providerIdentity,
			Timestamp:       time.Unix(int64(e.Response.CreatedAt), 0).UTC(),
			ResponseHeaders: a.responseHeaders,
		}

	case responses.ResponseOutputItemAddedEvent:
		a.handleOutputItemAdded(e, ch)

	case responses.ResponseTextDeltaEvent:
		itemID := a.resolveOptionalOutputItemID(e.ItemID, e.OutputIndex, e.JSON.OutputIndex.Valid())
		ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: itemID, Delta: e.Delta}
		if a.br.logprobsRequested && e.JSON.Logprobs.Valid() {
			a.logprobs = append(a.logprobs, convertTextDeltaLogprobs(e.Logprobs))
		}

	case responses.ResponseRefusalDeltaEvent:
		a.hasRefusal = true
		itemID := a.resolveOptionalOutputItemID(e.ItemID, e.OutputIndex, e.JSON.OutputIndex.Valid())
		ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: itemID, Delta: e.Delta}

	case responses.ResponseRefusalDoneEvent:
		a.hasRefusal = true

	case responses.ResponseOutputTextAnnotationAddedEvent:
		// Accumulate the raw annotation; attached to the text-end metadata.
		if raw := e.JSON.Annotation.Raw(); raw != "" {
			a.ongoingAnnotations = append(a.ongoingAnnotations, json.RawMessage(raw))
		} else if e.Annotation.Type != "" {
			if b, err := json.Marshal(e.Annotation); err == nil {
				a.ongoingAnnotations = append(a.ongoingAnnotations, b)
			}
		}
		a.emitAnnotationSource(e.JSON.Annotation.Raw(), e.Annotation, ch)

	case responses.ResponseFunctionCallArgumentsDeltaEvent:
		tc := a.ongoingToolCalls[e.OutputIndex]
		if tc != nil && tc.suppressInput {
			tc.bufferedDeltas = append(tc.bufferedDeltas, e.Delta)
			return
		}
		id := e.ItemID
		if tc != nil {
			id = tc.toolCallID
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: id, Delta: e.Delta}

	case responses.ResponseReasoningSummaryTextDeltaEvent:
		itemID := a.resolveOptionalOutputItemID(e.ItemID, e.OutputIndex, e.JSON.OutputIndex.Valid())
		ch <- provider.StreamPart{
			Type:             provider.PartReasoningDelta,
			ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
			Delta:            e.Delta,
			ProviderMetadata: itemIDMeta(a.providerOptionsName, itemID),
		}

	case responses.ResponseReasoningSummaryPartAddedEvent:
		itemID := a.resolveOptionalOutputItemID(e.ItemID, e.OutputIndex, e.JSON.OutputIndex.Valid())
		state := a.activeReasoning[itemID]
		if e.SummaryIndex > 0 && state != nil {
			state.summaryParts[e.SummaryIndex] = reasoningSummaryActive
			for _, index := range sortedReasoningSummaryIndices(state.summaryParts) {
				if state.summaryParts[index] == reasoningSummaryCanConclude {
					ch <- provider.StreamPart{
						Type:             provider.PartReasoningEnd,
						ID:               fmt.Sprintf("%s:%d", itemID, index),
						ProviderMetadata: itemIDMeta(a.providerOptionsName, itemID),
					}
					state.summaryParts[index] = reasoningSummaryConcluded
				}
			}
			ch <- provider.StreamPart{
				Type:             provider.PartReasoningStart,
				ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
				ProviderMetadata: reasoningMeta(a.providerOptionsName, itemID, state.encryptedContent),
			}
		}

	case responses.ResponseReasoningSummaryPartDoneEvent:
		itemID := a.resolveOptionalOutputItemID(e.ItemID, e.OutputIndex, e.JSON.OutputIndex.Valid())
		state := a.activeReasoning[itemID]
		if state == nil {
			break
		}
		if a.br.storeExplicitlyEnabled {
			ch <- provider.StreamPart{
				Type:             provider.PartReasoningEnd,
				ID:               fmt.Sprintf("%s:%d", itemID, e.SummaryIndex),
				ProviderMetadata: itemIDMeta(a.providerOptionsName, itemID),
			}
			state.summaryParts[e.SummaryIndex] = reasoningSummaryConcluded
		} else {
			state.summaryParts[e.SummaryIndex] = reasoningSummaryCanConclude
		}

	case responses.ResponseCustomToolCallInputDeltaEvent:
		id := e.ItemID
		if tc := a.ongoingToolCalls[e.OutputIndex]; tc != nil {
			id = tc.toolCallID
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: id, Delta: e.Delta}

	case responses.ResponseCodeInterpreterCallCodeDeltaEvent:
		id := e.ItemID
		if tc := a.ongoingToolCalls[e.OutputIndex]; tc != nil {
			if tc.codeInputDone {
				return
			}
			id = tc.toolCallID
			tc.codeHasDelta = tc.codeHasDelta || e.Delta != ""
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: id, Delta: jsonEscape(e.Delta)}

	case responses.ResponseCodeInterpreterCallCodeDoneEvent:
		if tc := a.ongoingToolCalls[e.OutputIndex]; tc != nil {
			a.emitCodeInterpreterToolCall(tc, e.Code, ch)
		}

	case responses.ResponseImageGenCallPartialImageEvent:
		preliminary := true
		result, _ := json.Marshal(map[string]any{"result": e.PartialImageB64})
		ch <- provider.StreamPart{
			Type:        provider.PartToolResult,
			ToolCallID:  e.ItemID,
			ToolName:    a.br.toolNameMapping.toCustomToolName("image_generation"),
			Result:      result,
			Preliminary: &preliminary,
		}

	case responses.ResponseOutputItemDoneEvent:
		a.handleOutputItemDone(e, ch)

	case responses.ResponseCompletedEvent:
		a.recordFinish(e.Response)

	case responses.ResponseIncompleteEvent:
		a.recordFinish(e.Response)

	case responses.ResponseFailedEvent:
		apiErr, valid := lateOpenAIStreamEventError(event, "", a.requestBody, a.response)
		if !valid {
			a.recordStreamError("")
			ch <- provider.StreamPart{Type: provider.PartError, APICallError: apiErr}
			break
		}
		if !a.encounteredStreamError && apiErr != nil {
			a.encounteredStreamError = true
			ch <- provider.StreamPart{Type: provider.PartError, APICallError: apiErr}
		}
		a.recordFailedFinish(e.Response)

	case responses.ResponseErrorEvent:
		apiErr, _ := lateOpenAIStreamEventError(event, e.Message, a.requestBody, a.response)
		a.emitErrorEvent(apiErr, ch)

	default:
		a.handleRawEvent(event.RawJSON(), ch)
	}
}

// handleOutputItemAdded emits start parts based on the added item type.
func (a *streamAdapter) handleOutputItemAdded(e responses.ResponseOutputItemAddedEvent, ch chan<- provider.StreamPart) {
	switch v := e.Item.AsAny().(type) {
	case responses.ResponseOutputMessage:
		a.activeOutputItemIDs[e.OutputIndex] = v.ID
		a.ongoingAnnotations = nil
		a.ongoingCitations = nil
		a.activeMessagePhase = string(v.Phase)
		ch <- provider.StreamPart{Type: provider.PartTextStart, ID: v.ID, ProviderMetadata: textMeta(a.providerOptionsName, v.ID, string(v.Phase), nil)}

	case responses.ResponseFunctionToolCall:
		suppress := a.br.isUndeclaredParallelTool(v.Name)
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: v.Name, toolCallID: v.CallID, suppressInput: suppress, async: presentAsync(v.Async, v.JSON.Async.Valid())}
		if !suppress {
			ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.CallID, ToolName: v.Name}
		}

	case responses.ResponseReasoningItem:
		a.activeOutputItemIDs[e.OutputIndex] = v.ID
		a.activeReasoning[v.ID] = &activeReasoningState{
			encryptedContent: v.EncryptedContent,
			summaryParts:     map[int64]reasoningSummaryState{0: reasoningSummaryActive},
		}
		ch <- provider.StreamPart{
			Type:             provider.PartReasoningStart,
			ID:               fmt.Sprintf("%s:0", v.ID),
			ProviderMetadata: reasoningMeta(a.providerOptionsName, v.ID, v.EncryptedContent),
		}

	case responses.ResponseFunctionWebSearch:
		name := a.br.webSearchCustomToolName()
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: v.ID}
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.ID, ToolName: name, ProviderExecuted: true}
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.ID}
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.ID, ToolName: name, Input: "{}", ProviderExecuted: true}

	case responses.ResponseFileSearchToolCall:
		name := a.br.toolNameMapping.toCustomToolName("file_search")
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.ID, ToolName: name, Input: "{}", ProviderExecuted: true}

	case responses.ResponseCustomToolCall:
		toolName := v.Name
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: toolName, toolCallID: v.CallID, async: presentAsync(v.Async, v.JSON.Async.Valid())}
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.CallID, ToolName: toolName, InputEncoding: provider.ToolInputEncodingText}

	case responses.ResponseComputerToolCall:
		if v.CallID == "" {
			name := a.br.toolNameMapping.toCustomToolName("computer")
			a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: v.ID}
			ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.ID, ToolName: name}
			break
		}
		name := a.br.toolNameMapping.toCustomToolName("computer")
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: v.CallID}
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.CallID, ToolName: name}

	case responses.ResponseCodeInterpreterToolCall:
		name := a.br.toolNameMapping.toCustomToolName("code_interpreter")
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: v.ID, containerID: v.ContainerID}
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.ID, ToolName: name, ProviderExecuted: true}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.ID, Delta: `{"containerId":"` + jsonEscape(v.ContainerID) + `","code":"`}

	case responses.ResponseOutputItemImageGenerationCall:
		name := a.br.toolNameMapping.toCustomToolName("image_generation")
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.ID, ToolName: name, Input: "{}", ProviderExecuted: true}

	case responses.ResponseToolSearchCall:
		name := a.br.toolNameMapping.toCustomToolName("tool_search")
		toolCallID := v.ID
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: toolCallID}
		if v.Execution == "server" {
			ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: toolCallID, ToolName: name, ProviderExecuted: true}
		}

	case responses.ResponseApplyPatchToolCall:
		name := a.br.toolNameMapping.toCustomToolName("apply_patch")
		tc := &ongoingToolCall{toolName: name, toolCallID: v.CallID}
		a.ongoingToolCalls[e.OutputIndex] = tc
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.CallID, ToolName: name}
		if v.Operation.Type == "delete_file" {
			input := applyPatchInput(v.CallID, v.Operation)
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.CallID, Delta: string(input)}
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.CallID}
			tc.applyPatchDone = true
		} else {
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.CallID, Delta: `{"callId":"` + jsonEscape(v.CallID) + `","operation":{"type":"` + jsonEscape(v.Operation.Type) + `","path":"` + jsonEscape(v.Operation.Path) + `","diff":"`}
		}

	case responses.ResponseFunctionShellToolCall:
		name := a.br.toolNameMapping.toCustomToolName("shell")
		a.ongoingToolCalls[e.OutputIndex] = &ongoingToolCall{toolName: name, toolCallID: v.CallID}

	case responses.ResponseOutputItemLocalShellCall:
	}
}

// handleOutputItemDone emits end/call/result parts based on the done item type.
func (a *streamAdapter) handleOutputItemDone(e responses.ResponseOutputItemDoneEvent, ch chan<- provider.StreamPart) {
	switch v := e.Item.AsAny().(type) {
	case responses.ResponseOutputMessage:
		itemID := a.resolveOutputItemID(v.ID, e.OutputIndex)
		phase := string(v.Phase)
		if phase == "" {
			phase = a.activeMessagePhase
		}
		a.activeMessagePhase = ""
		ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: itemID, Citations: a.ongoingCitations, ProviderMetadata: textEndMeta(a.providerOptionsName, itemID, phase, a.ongoingAnnotations)}
		a.ongoingAnnotations = nil
		a.ongoingCitations = nil
		delete(a.activeOutputItemIDs, e.OutputIndex)

	case responses.ResponseFunctionToolCall:
		a.hasFunctionCall = true
		ongoing := a.ongoingToolCalls[e.OutputIndex]
		delete(a.ongoingToolCalls, e.OutputIndex)
		if a.br.isUndeclaredParallelTool(v.Name) {
			if expanded := a.br.expandParallelToolCall(v, a.providerOptionsName); expanded != nil {
				for _, call := range expanded {
					ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: call.ToolCallID, ToolName: call.ToolName}
					ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: call.ToolCallID, Delta: string(call.Input)}
					ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: call.ToolCallID}
					ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: call.ToolCallID, ToolName: call.ToolName, Input: string(call.Input), ProviderMetadata: call.ProviderMetadata}
				}
				return
			}
			ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: v.CallID, ToolName: v.Name}
			if ongoing != nil && len(ongoing.bufferedDeltas) > 0 {
				for _, delta := range ongoing.bufferedDeltas {
					ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.CallID, Delta: delta}
				}
			} else if v.Arguments != "" {
				ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.CallID, Delta: v.Arguments}
			}
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.CallID, ProviderMetadata: itemIDAndNamespaceMeta(a.providerOptionsName, "", v.Namespace)}
		ch <- provider.StreamPart{
			Type:             provider.PartToolCall,
			ToolCallID:       v.CallID,
			ToolName:         v.Name,
			Input:            orEmptyObject(v.Arguments),
			ProviderMetadata: toolCallMeta(a.providerOptionsName, v.ID, v.Namespace, v.Caller.Type, v.Caller.CallerID, asyncFromDone(v.Async, v.JSON.Async.Valid(), ongoing)),
		}

	case responses.ResponseOutputItemProgram:
		name := a.br.toolNameMapping.toCustomToolName("programmatic_tool_calling")
		input, _ := marshalToolInput(map[string]any{"code": v.Code, "fingerprint": v.Fingerprint})
		ch <- provider.StreamPart{
			Type:             provider.PartToolCall,
			ToolCallID:       v.CallID,
			ToolName:         name,
			Input:            string(input),
			ProviderExecuted: true,
			ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID),
		}

	case responses.ResponseOutputItemProgramOutput:
		name := a.br.toolNameMapping.toCustomToolName("programmatic_tool_calling")
		result, _ := json.Marshal(map[string]any{"result": v.Result, "status": v.Status})
		ch <- provider.StreamPart{
			Type:             provider.PartToolResult,
			ToolCallID:       v.CallID,
			ToolName:         name,
			Result:           result,
			ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID),
		}

	case responses.ResponseReasoningItem:
		itemID := a.resolveOutputItemID(v.ID, e.OutputIndex)
		state := a.activeReasoning[itemID]
		if state != nil {
			for _, index := range sortedReasoningSummaryIndices(state.summaryParts) {
				status := state.summaryParts[index]
				if status != reasoningSummaryActive && status != reasoningSummaryCanConclude {
					continue
				}
				ch <- provider.StreamPart{
					Type:             provider.PartReasoningEnd,
					ID:               fmt.Sprintf("%s:%d", itemID, index),
					ProviderMetadata: reasoningMeta(a.providerOptionsName, itemID, v.EncryptedContent),
				}
			}
			delete(a.activeReasoning, itemID)
		}
		delete(a.activeOutputItemIDs, e.OutputIndex)

	case responses.ResponseFunctionWebSearch:
		delete(a.ongoingToolCalls, e.OutputIndex)
		result, isError := webSearchResult(v)
		ch <- provider.StreamPart{
			Type:       provider.PartToolResult,
			ToolCallID: v.ID,
			ToolName:   a.br.webSearchCustomToolName(),
			Result:     result,
			IsError:    isError,
		}
		sources := webSearchSources(v.Action, a.generateID)
		a.hasWebSearchSources = a.hasWebSearchSources || len(sources) > 0
		a.emitSources(sources, ch)

	case responses.ResponseFileSearchToolCall:
		name := a.br.toolNameMapping.toCustomToolName("file_search")
		ch <- provider.StreamPart{
			Type:       provider.PartToolResult,
			ToolCallID: v.ID,
			ToolName:   name,
			Result:     fileSearchOutput(v.Queries, v.Results),
		}
		a.hasFileSearchResults = a.hasFileSearchResults || len(v.Results) > 0
		a.emitSources(fileSearchSources(v.Results, a.retrievedFileIDs, a.generateID, a.providerOptionsName), ch)

	case responses.ResponseCustomToolCall:
		a.hasFunctionCall = true
		ongoing := a.ongoingToolCalls[e.OutputIndex]
		delete(a.ongoingToolCalls, e.OutputIndex)
		input, _ := marshalToolInput(v.Input)
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.CallID}
		ch <- provider.StreamPart{
			Type:             provider.PartToolCall,
			ToolCallID:       v.CallID,
			ToolName:         v.Name,
			Input:            string(input),
			ProviderMetadata: toolCallMeta(a.providerOptionsName, v.ID, "", "", "", asyncFromDone(v.Async, v.JSON.Async.Valid(), ongoing)),
		}

	case responses.ResponseComputerToolCall:
		delete(a.ongoingToolCalls, e.OutputIndex)
		if v.CallID == "" {
			name := a.br.toolNameMapping.toCustomToolName("computer_use")
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.ID}
			ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.ID, ToolName: name, Input: "", ProviderExecuted: true}
			result, _ := json.Marshal(map[string]any{"type": "computer_use_tool_result", "status": orDefaultStatus(string(v.Status))})
			ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: v.ID, ToolName: name, Result: result}
			break
		}

		a.hasFunctionCall = true
		input, err := mapComputerCallInput(v)
		if err != nil {
			a.outputConversionFailed = true
			ch <- provider.StreamPart{Type: provider.PartError, APICallError: wrapAsAPICallError(err)}
			return
		}
		name := a.br.toolNameMapping.toCustomToolName("computer")
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: v.CallID, Delta: string(input)}
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: v.CallID}
		ch <- provider.StreamPart{
			Type:             provider.PartToolCall,
			ToolCallID:       v.CallID,
			ToolName:         name,
			Input:            string(input),
			ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID),
		}

	case responses.ResponseCodeInterpreterToolCall:
		name := a.br.toolNameMapping.toCustomToolName("code_interpreter")
		tc := a.ongoingToolCalls[e.OutputIndex]
		if tc == nil {
			tc = &ongoingToolCall{toolName: name, toolCallID: v.ID, codeInputDone: true}
		}
		if v.JSON.ContainerID.Valid() {
			tc.containerID = v.ContainerID
		}
		a.emitCodeInterpreterToolCall(tc, v.Code, ch)
		delete(a.ongoingToolCalls, e.OutputIndex)
		ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: v.ID, ToolName: name, Result: codeInterpreterOutput(v.Outputs)}

	case responses.ResponseOutputItemImageGenerationCall:
		name := a.br.toolNameMapping.toCustomToolName("image_generation")
		result, _ := json.Marshal(map[string]any{"result": v.Result})
		ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: v.ID, ToolName: name, Result: result}

	case responses.ResponseToolSearchCall:
		name := a.br.toolNameMapping.toCustomToolName("tool_search")
		tc := a.ongoingToolCalls[e.OutputIndex]
		delete(a.ongoingToolCalls, e.OutputIndex)
		toolCallID := v.CallID
		if toolCallID == "" {
			toolCallID = v.ID
		}
		if v.Execution == "server" {
			if tc != nil {
				toolCallID = tc.toolCallID
			}
			a.hostedToolSearchCallIDs = append(a.hostedToolSearchCallIDs, toolCallID)
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: toolCallID}
		} else {
			ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: toolCallID, ToolName: name}
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: toolCallID}
		}
		input, _ := marshalToolInput(toolSearchStreamInput(v.Arguments, v.Execution == "server", toolCallID))
		part := provider.StreamPart{Type: provider.PartToolCall, ToolCallID: toolCallID, ToolName: name, Input: string(input), ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID)}
		if v.Execution == "server" {
			part.ProviderExecuted = true
		}
		ch <- part

	case responses.ResponseToolSearchOutputItem:
		name := a.br.toolNameMapping.toCustomToolName("tool_search")
		toolCallID := v.CallID
		if toolCallID == "" {
			if len(a.hostedToolSearchCallIDs) > 0 {
				toolCallID = a.hostedToolSearchCallIDs[0]
				a.hostedToolSearchCallIDs = a.hostedToolSearchCallIDs[1:]
			} else {
				toolCallID = v.ID
			}
		}
		result := toolSearchOutput(v.RawJSON())
		ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: toolCallID, ToolName: name, Result: result, ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID)}

	case responses.ResponseApplyPatchToolCall:
		name := a.br.toolNameMapping.toCustomToolName("apply_patch")
		tc := a.ongoingToolCalls[e.OutputIndex]
		if tc != nil && !tc.applyPatchDone && v.Operation.Type != "delete_file" {
			if !tc.applyPatchHasDiff {
				ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: jsonEscape(v.Operation.Diff)}
			}
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: `"}}`}
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: tc.toolCallID}
			tc.applyPatchDone = true
		}
		if tc != nil && v.Status == responses.ResponseApplyPatchToolCallStatusCompleted {
			a.hasFunctionCall = true
			input := applyPatchInput(v.CallID, v.Operation)
			ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.CallID, ToolName: name, Input: string(input), ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID)}
		}
		delete(a.ongoingToolCalls, e.OutputIndex)

	case responses.ResponseFunctionShellToolCall:
		name := a.br.toolNameMapping.toCustomToolName("shell")
		delete(a.ongoingToolCalls, e.OutputIndex)
		input := shellInput(v.Action.RawJSON(), v.Action.Commands)
		part := provider.StreamPart{Type: provider.PartToolCall, ToolCallID: v.CallID, ToolName: name, Input: string(input), ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID)}
		if a.br.isShellProviderExecuted {
			part.ProviderExecuted = true
		}
		ch <- part

	case responses.ResponseFunctionShellToolCallOutput:
		name := a.br.toolNameMapping.toCustomToolName("shell")
		result := shellOutput(v.RawJSON())
		ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: v.CallID, ToolName: name, Result: result}

	case responses.ResponseCompactionItem:
		ch <- provider.StreamPart{
			Type:             provider.PartCustom,
			Kind:             "openai.compaction",
			ProviderMetadata: compactionMetadata(a.providerOptionsName, v.ID, v.EncryptedContent),
		}

	case responses.ResponseOutputItemLocalShellCall:
		name := a.br.toolNameMapping.toCustomToolName("local_shell")
		input := localShellInput(v.RawJSON())
		ch <- provider.StreamPart{
			Type:             provider.PartToolCall,
			ToolCallID:       v.CallID,
			ToolName:         name,
			Input:            string(input),
			ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID),
		}

	case responses.ResponseOutputItemMcpCall:
		toolCallID := v.ID
		if v.JSON.ApprovalRequestID.Valid() || v.ApprovalRequestID != "" {
			if mapped := a.streamApprovalToolCallIDs[v.ApprovalRequestID]; mapped != "" {
				toolCallID = mapped
			} else if mapped := a.br.approvalRequestToolCallIDs[v.ApprovalRequestID]; mapped != "" {
				toolCallID = mapped
			}
		}
		toolName := "mcp." + v.Name
		result, err := mcpCallResult(v)
		if err != nil {
			a.outputConversionFailed = true
			ch <- provider.StreamPart{Type: provider.PartError, APICallError: wrapAsAPICallError(err)}
			return
		}
		dyn := true
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: toolCallID, ToolName: toolName, Input: orEmptyObject(v.Arguments), ProviderExecuted: true, Dynamic: &dyn}
		ch <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: toolCallID, ToolName: toolName, Result: result, ProviderMetadata: itemIDMeta(a.providerOptionsName, v.ID)}

	case responses.ResponseOutputItemMcpApprovalRequest:
		toolName := "mcp." + v.Name
		dummyID := a.generateID()
		approvalID := mcpApprovalRequestID(v)
		a.streamApprovalToolCallIDs[approvalID] = dummyID
		dyn := true
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: dummyID, ToolName: toolName, Input: orEmptyObject(v.Arguments), ProviderExecuted: true, Dynamic: &dyn}
		ch <- provider.StreamPart{Type: provider.PartToolApprovalRequest, ApprovalID: approvalID, ToolCallID: dummyID}
	}
}

func (a *streamAdapter) emitCodeInterpreterToolCall(tc *ongoingToolCall, code string, ch chan<- provider.StreamPart) {
	if !tc.codeInputDone {
		if !tc.codeHasDelta && code != "" {
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: jsonEscape(code)}
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: `"}`}
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: tc.toolCallID}
		tc.codeInputDone = true
	}
	if !tc.toolCallEmitted {
		input, _ := marshalToolInput(map[string]any{"code": code, "containerId": tc.containerID})
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: tc.toolCallID, ToolName: tc.toolName, Input: string(input), ProviderExecuted: true}
		tc.toolCallEmitted = true
	}
}

func (a *streamAdapter) resolveOutputItemID(itemID string, outputIndex int64) string {
	if activeID := a.activeOutputItemIDs[outputIndex]; activeID != "" {
		return activeID
	}
	return itemID
}

func (a *streamAdapter) resolveOptionalOutputItemID(itemID string, outputIndex int64, outputIndexPresent bool) string {
	if !outputIndexPresent {
		return itemID
	}
	return a.resolveOutputItemID(itemID, outputIndex)
}

func (a *streamAdapter) emitAnnotationSource(raw string, annotation any, ch chan<- provider.StreamPart) {
	var union responses.ResponseOutputTextAnnotationUnion
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &union); err != nil {
			return
		}
	} else if annotation != nil {
		b, err := json.Marshal(annotation)
		if err != nil {
			return
		}
		if err := json.Unmarshal(b, &union); err != nil {
			return
		}
	} else {
		return
	}
	a.ongoingCitations = append(a.ongoingCitations, convertCitationAnnotations([]responses.ResponseOutputTextAnnotationUnion{union}, a.providerOptionsName)...)
	if union.Type == annotationURLCitation || union.Type == annotationFileCitation {
		a.fallbackAnnotations = append(a.fallbackAnnotations, union)
		return
	}
	a.emitConvertedAnnotation(union, ch)
}

func (a *streamAdapter) emitConvertedAnnotation(annotation responses.ResponseOutputTextAnnotationUnion, ch chan<- provider.StreamPart) {
	if part, ok := convertAnnotation(annotation, a.generateID, a.providerOptionsName); ok {
		source := sourceInfo(part)
		ch <- provider.StreamPart{Type: provider.PartSource, Source: &source}
	}
}

func (a *streamAdapter) emitSources(sources []provider.GenerateContentPart, ch chan<- provider.StreamPart) {
	for _, part := range sources {
		source := sourceInfo(part)
		ch <- provider.StreamPart{Type: provider.PartSource, Source: &source}
	}
}

func (a *streamAdapter) handleRawEvent(raw string, ch chan<- provider.StreamPart) {
	var event struct {
		Type        string `json:"type"`
		OutputIndex int64  `json:"output_index"`
		Delta       string `json:"delta"`
		Diff        string `json:"diff"`
	}
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		return
	}
	tc := a.ongoingToolCalls[event.OutputIndex]
	if tc == nil {
		return
	}
	switch event.Type {
	case "response.apply_patch_call_operation_diff.delta":
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: jsonEscape(event.Delta)}
		tc.applyPatchHasDiff = tc.applyPatchHasDiff || event.Delta != ""
	case "response.apply_patch_call_operation_diff.done":
		if !tc.applyPatchHasDiff {
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: jsonEscape(event.Diff)}
			tc.applyPatchHasDiff = true
		}
		if !tc.applyPatchDone {
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: tc.toolCallID, Delta: `"}}`}
			ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: tc.toolCallID}
			tc.applyPatchDone = true
		}
	}
}

// jsonEscape returns the JSON-escaped form of s without the surrounding quotes,
// so it can be appended into an open JSON string literal in a tool input delta.
func jsonEscape(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return s
	}
	escaped := strings.TrimSpace(b.String())
	if len(escaped) >= 2 {
		return escaped[1 : len(escaped)-1]
	}
	return s
}

func (a *streamAdapter) recordFinish(resp responses.Response) {
	if !a.encounteredStreamError {
		a.finishReason = mapFinishReason(resp.IncompleteDetails.Reason, a.hasFunctionCall, a.hasRefusal)
	}
	a.finishResponse = &resp
}

func (a *streamAdapter) recordFailedFinish(resp responses.Response) {
	a.finishDisposition = provider.StreamNativeFailedFinish
	a.finishReason = provider.FinishReason{Unified: provider.FinishReasonError, Raw: "error"}
	if resp.IncompleteDetails.Reason != "" {
		a.finishReason = mapFinishReason(resp.IncompleteDetails.Reason, a.hasFunctionCall, a.hasRefusal)
	}
	a.finishResponse = &resp
}

func (a *streamAdapter) emitErrorEvent(apiErr *provider.APICallError, ch chan<- provider.StreamPart) {
	if apiErr.Stream.Origin == provider.StreamErrorDecode {
		a.recordStreamError("")
	} else {
		a.recordStreamError("error")
	}
	ch <- provider.StreamPart{Type: provider.PartError, APICallError: apiErr}
}

func (a *streamAdapter) recordStreamError(raw string) {
	a.encounteredStreamError = true
	a.finishReason = provider.FinishReason{Unified: provider.FinishReasonError, Raw: raw}
}

func (a *streamAdapter) flush(ch chan<- provider.StreamPart) {
	for _, annotation := range a.fallbackAnnotations {
		if fallbackSourceSuppressed(annotation.Type, a.hasWebSearchSources, a.hasFileSearchResults) {
			continue
		}
		a.emitConvertedAnnotation(annotation, ch)
	}
	a.fallbackAnnotations = nil
	indices := make([]int64, 0, len(a.ongoingToolCalls))
	for index, call := range a.ongoingToolCalls {
		if call.suppressInput {
			indices = append(indices, index)
		}
	}
	slices.Sort(indices)
	for _, index := range indices {
		call := a.ongoingToolCalls[index]
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: call.toolCallID, ToolName: call.toolName}
		for _, delta := range call.bufferedDeltas {
			ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: call.toolCallID, Delta: delta}
		}
	}
	if a.outputConversionFailed && a.finishReason.Unified == provider.FinishReasonInterrupted {
		return
	}
	resp := a.finishResponse
	if resp == nil {
		resp = &responses.Response{ID: a.responseID}
	}
	if a.responseID != "" && resp.ID != a.responseID {
		created := *resp
		created.ID = a.responseID
		resp = &created
	}
	usage := convertResponseUsage(resp.Usage)
	ch <- provider.StreamPart{
		Type:             provider.PartFinish,
		Disposition:      a.finishDisposition,
		FinishReason:     &a.finishReason,
		Usage:            &usage,
		ProviderMetadata: responseMeta(a.providerOptionsName, resp, a.logprobs),
	}
}
