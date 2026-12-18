package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

type transformedStep struct {
	stepDraft
	started     bool
	finished    bool
	hasResponse bool

	texts          map[string]*transformedBlock
	reasoning      map[string]*transformedBlock
	blocks         map[int]*transformedBlock
	reasoningFiles map[int]ReasoningFileOutput
	resultIndices  []int
	hostedErrors   map[string][]ToolResult

	outputID      string
	outputStarted bool
	outputBuffer  strings.Builder
	outputMeta    provider.ProviderMetadata
}

type transformedBlock struct {
	index int
	text  strings.Builder
	meta  provider.ProviderMetadata
}

func newTransformedStep() *transformedStep {
	return &transformedStep{
		texts:     make(map[string]*transformedBlock),
		reasoning: make(map[string]*transformedBlock),
		blocks:    make(map[int]*transformedBlock),
	}
}

func (s *transformedStep) record(r *StreamTextResult, output Output, part TextStreamPart, publish func(TextStreamPart)) error {
	switch p := part.(type) {
	case StreamStartStep:
		if s.started {
			return errors.New("aisdk: stream transform emitted duplicate start-step")
		}
		s.started = true
		s.Warnings = p.Warnings
		if p.Request != nil {
			s.Request = *p.Request
		}
	case StreamFinishStep:
		if !s.started || s.finished {
			return errors.New("aisdk: stream transform emitted an unmatched finish-step")
		}
		s.flushOutput(publish)
		s.finished = true
		s.FinishReason = p.FinishReason
		s.ProviderMetadata = p.ProviderMetadata
		if p.Usage != nil {
			s.Usage = *p.Usage
		}
		if p.Response != nil {
			s.Response.ResponseMetadata = *p.Response
			s.hasResponse = true
		}
	case StreamTextStart:
		if output != nil && !s.outputStarted {
			s.outputID, s.outputStarted = p.ID, true
		}
		s.block(s.texts, p.ID, provider.ContentPartTypeText, p.ProviderMetadata)
	case StreamTextDelta:
		block := s.block(s.texts, p.ID, provider.ContentPartTypeText, p.ProviderMetadata)
		block.text.WriteString(p.Text)
		if output != nil {
			if !s.outputStarted {
				s.outputID, s.outputStarted = p.ID, true
			}
			if p.ID == s.outputID {
				if p.ProviderMetadata != nil {
					s.outputMeta = p.ProviderMetadata
				}
				if p.Text != "" || p.ProviderMetadata == nil {
					s.outputBuffer.WriteString(p.Text)
					if r.emitPartialOutput(output, block.text.String()) {
						s.flushOutput(publish)
					}
					return nil
				}
			}
		}
	case StreamTextEnd:
		if s.outputStarted && s.outputID == p.ID {
			s.flushOutput(publish)
		}
		block := s.block(s.texts, p.ID, provider.ContentPartTypeText, p.ProviderMetadata)
		if p.Citations != nil {
			if s.responseCitations == nil {
				s.responseCitations = make(map[int][]provider.Citation)
			}
			s.responseCitations[block.index] = cloneCitations(p.Citations)
		}
	case StreamReasoningStart:
		s.block(s.reasoning, p.ID, provider.ContentPartTypeReasoning, p.ProviderMetadata)
	case StreamReasoningDelta:
		block := s.block(s.reasoning, p.ID, provider.ContentPartTypeReasoning, p.ProviderMetadata)
		block.text.WriteString(p.Text)
	case StreamReasoningEnd:
		s.block(s.reasoning, p.ID, provider.ContentPartTypeReasoning, p.ProviderMetadata)
	case StreamFile:
		s.Files = append(s.Files, p.File)
		s.responseContent = append(s.responseContent, transformFilePart(provider.ContentPartTypeFile, p.File, p.ProviderMetadata))
	case StreamReasoningFile:
		if s.reasoningFiles == nil {
			s.reasoningFiles = make(map[int]ReasoningFileOutput)
		}
		s.reasoningFiles[len(s.responseContent)] = ReasoningFileOutput(p)
		s.responseContent = append(s.responseContent, transformFilePart(provider.ContentPartTypeReasoningFile, p.File, p.ProviderMetadata))
	case StreamSource:
		src := p.Source
		s.Sources = append(s.Sources, src)
		s.responseContent = append(s.responseContent, provider.ContentPart{
			Type: provider.ContentPartTypeSource, SourceType: src.SourceType, ID: src.ID,
			URL: src.URL, Title: src.Title, MediaType: src.MediaType, Filename: optionalInputFilename(src.Filename),
			ProviderOptions: providerMetadataToOptions(src.ProviderMetadata),
		})
	case StreamCustom:
		s.responseContent = append(s.responseContent, provider.ContentPart{
			Type: provider.ContentPartTypeCustom, Kind: p.Kind, ProviderOptions: providerMetadataToOptions(p.ProviderMetadata),
		})
	case StreamToolCall:
		s.ToolCalls = append(s.ToolCalls, ToolCall{
			ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, Invalid: p.Invalid, Error: p.Error,
			ProviderExecuted: p.ProviderExecuted, Dynamic: p.Dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata,
		})
		input := p.Input
		if p.Invalid && !isJSONObject(input) {
			input = []byte(`{}`)
		}
		s.responseContent = append(s.responseContent, provider.ContentPart{
			Type: provider.ContentPartTypeToolCall, ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: input,
			ProviderExecuted: p.ProviderExecuted, ProviderOptions: providerMetadataToOptions(p.ProviderMetadata),
		})
	case StreamToolResult:
		if !p.Preliminary {
			s.resultIndices = append(s.resultIndices, len(s.toolOutcomes))
			s.addToolOutcome(ToolResult{
				ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, Output: p.Output, IsError: p.IsError,
				ProviderExecuted: p.ProviderExecuted, Dynamic: p.Dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata,
			})
		}
	case StreamToolError:
		if p.Error == nil {
			return errors.New("aisdk: stream transform emitted a tool error without an error")
		}
		if !p.Preliminary {
			s.addToolOutcome(s.toolErrorResult(p))
		}
	case StreamToolApprovalRequest:
		s.ToolApprovalRequests = append(s.ToolApprovalRequests, ToolApprovalRequest(p))
		s.responseContent = append(s.responseContent, provider.ContentPart{
			Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: p.ApprovalID, ToolCallID: p.ToolCallID,
			ToolName: p.ToolName, Signature: p.Signature, IsAutomatic: p.IsAutomatic, Reason: p.Reason,
			ProviderOptions: providerMetadataToOptions(p.ProviderMetadata),
		})
	case StreamToolApprovalResponse:
		s.ToolApprovalResponses = append(s.ToolApprovalResponses, ToolApprovalResponse(p))
		approved := p.Approved
		s.responseContent = append(s.responseContent, provider.ContentPart{
			Type: provider.ContentPartTypeToolApprovalResponse, ApprovalID: p.ApprovalID, ToolCallID: p.ToolCallID,
			ToolName: p.ToolName, Approved: &approved, Reason: p.Reason,
			ProviderExecuted: p.ProviderExecuted, ProviderOptions: providerMetadataToOptions(p.ProviderMetadata),
		})
	}
	publish(part)
	return nil
}

func (s *transformedStep) block(byID map[string]*transformedBlock, id string, kind provider.ContentPartType, meta provider.ProviderMetadata) *transformedBlock {
	block := byID[id]
	if block == nil {
		block = &transformedBlock{index: len(s.responseContent)}
		byID[id] = block
		s.blocks[block.index] = block
		s.responseContent = append(s.responseContent, provider.ContentPart{Type: kind})
	}
	if meta != nil {
		block.meta = meta
	}
	return block
}

func (s *transformedStep) flushOutput(publish func(TextStreamPart)) {
	if s.outputBuffer.Len() > 0 {
		publish(StreamTextDelta{ID: s.outputID, Text: s.outputBuffer.String(), ProviderMetadata: s.outputMeta})
		s.outputBuffer.Reset()
	}
}

func transformFilePart(kind provider.ContentPartType, file GeneratedFile, meta provider.ProviderMetadata) provider.ContentPart {
	return provider.ContentPart{Type: kind, Data: generatedFileData(file), MediaType: file.MediaType, ProviderOptions: providerMetadataToOptions(meta)}
}

func (s *transformedStep) toolErrorResult(p StreamToolError) ToolResult {
	result := ToolResult{
		ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, IsError: true, Error: p.Error,
		ProviderExecuted: p.ProviderExecuted, Dynamic: p.Dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata,
	}
	if !p.ProviderExecuted {
		result.ModelOutput = &provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: p.Error.Error()}
		return result
	}
	for _, original := range s.hostedErrors[p.ToolCallID] {
		if original.Error == p.Error && original.ToolName == p.ToolName {
			result.Output = original.Output
			return result
		}
	}
	result.Output, _ = json.Marshal(p.Error.Error())
	return result
}

func (s *transformedStep) rememberHostedError(result ToolResult) {
	if s.hostedErrors == nil {
		s.hostedErrors = make(map[string][]ToolResult)
	}
	s.hostedErrors[result.ToolCallID] = append(s.hostedErrors[result.ToolCallID], result)
}

func (s *transformedStep) addToolOutcome(result ToolResult) {
	s.toolOutcomes = append(s.toolOutcomes, result)
	s.responseContent = append(s.responseContent, provider.ContentPart{
		Type: provider.ContentPartTypeToolResult, ToolCallID: result.ToolCallID, ToolName: result.ToolName,
		ProviderExecuted: result.ProviderExecuted, ProviderOptions: providerMetadataToOptions(result.ProviderMetadata),
	})
}

func (s *transformedStep) result(ctx context.Context, raw stepDraft, tools ToolSet) (StepResult, error) {
	s.StepNumber, s.StepType, s.Model = raw.StepNumber, raw.StepType, raw.Model
	s.Response.Headers = raw.Response.Headers
	if !s.hasResponse {
		s.Response.ResponseMetadata = raw.Response.ResponseMetadata
	}
	var text, reasoning strings.Builder
	for i := range s.responseContent {
		part := &s.responseContent[i]
		if block, ok := s.blocks[i]; ok {
			part.Text = block.text.String()
			part.ProviderOptions = providerMetadataToOptions(block.meta)
		}
		switch part.Type {
		case provider.ContentPartTypeText:
			text.WriteString(part.Text)
		case provider.ContentPartTypeReasoning:
			reasoning.WriteString(part.Text)
			s.Reasoning = append(s.Reasoning, ReasoningTextOutput{Text: part.Text, ProviderMetadata: s.blocks[i].meta})
		case provider.ContentPartTypeReasoningFile:
			s.Reasoning = append(s.Reasoning, s.reasoningFiles[i])
		}
	}
	s.Text, s.ReasoningText = text.String(), reasoning.String()

	for _, i := range s.resultIndices {
		result := s.toolOutcomes[i]
		if convert := tools[result.ToolName].ToModelOutput; convert != nil {
			if err := ctx.Err(); err != nil {
				return StepResult{}, err
			}
			modelOutput, err := convert(ToolOutputContext{ToolCallID: result.ToolCallID, Input: result.Input, Output: result.Output})
			if err != nil {
				return StepResult{}, fmt.Errorf("aisdk: converting transformed tool result: %w", err)
			}
			result.ModelOutput = modelOutput
			s.toolOutcomes[i] = result
		}
		s.ToolResults = append(s.ToolResults, result)
	}
	var outcomeIndex int
	for i := range s.responseContent {
		part := &s.responseContent[i]
		if part.Type == provider.ContentPartTypeToolResult {
			part.Output = toolResultOutput(s.toolOutcomes[outcomeIndex])
			outcomeIndex++
		}
	}
	if len(s.ToolResults) > 1 {
		sortToolResultsByCall(s.ToolCalls, s.ToolResults)
	}
	for _, approval := range s.ToolApprovalResponses {
		if !approval.Approved && !approval.ProviderExecuted {
			s.toolOutcomes = append(s.toolOutcomes, ToolResult{ToolCallID: approval.ToolCallID, ToolName: approval.ToolName,
				ModelOutput: &provider.ToolResultOutput{Type: provider.ToolOutputExecutionDenied, Reason: denialReason(approval.Reason)},
			})
		}
	}
	s.Content = buildContent(s.StepResult, s.toolOutcomes)
	s.Response.Messages = ToResponseMessages(s.responseContent)
	return s.StepResult, nil
}
