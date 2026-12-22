package aisdk

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/ai-sdk/internal/provideroptions"
	"github.com/grafana/ai-sdk/provider"
)

const (
	// defaultStreamBuffer is the channel buffer size for stream channels.
	defaultStreamBuffer = 256
	// deniedApprovalCorrelationProvider is the provider options namespace
	// upstream generateText uses to correlate provider-executed denials.
	deniedApprovalCorrelationProvider = "openai"
)

// ErrNoOutputGenerated is returned when a model stream ends before producing output.
var ErrNoOutputGenerated = errors.New("aisdk: no output generated")

// StreamTextResult holds the result of a StreamText call.
// It provides both a streaming interface (FullStream) and blocking accessors
// that resolve after the stream completes.
type StreamTextResult struct {
	fullStream chan TextStreamPart
	done       chan struct{}
	// ctxDone is the run context's cancellation channel, read by emit so a
	// cancelled or timed-out run is not held open by a consumer that stopped
	// reading. run sets it before its first emit.
	ctxDone   <-chan struct{}
	consumed  atomic.Bool
	mu        sync.Mutex
	toolTypes map[string]UserToolType

	steps                   []StepResult
	initialResponseMessages []provider.Message
	totalUsage              provider.Usage
	lastStep                *StepResult
	transformedFinish       *StreamFinish
	allWarnings             []provider.Warning
	provMeta                provider.ProviderMetadata
	lastResponse            ResponseMetadata
	firstError              error
	abortErr                error

	outputValue any
	outputErr   error

	partialOutputStream *losslessStream[json.RawMessage]
	elementStream       *losslessStream[json.RawMessage]
	lastPartialJSON     string
	emittedElementCount int
	elementStreamErr    error
	usedTextIDs         map[string]struct{}
	usedReasoningIDs    map[string]struct{}
	transforms          *streamTransforms
}

// StreamText starts an LLM streaming call with multi-step tool execution.
// It returns immediately; consume events via FullStream() or convert to
// SSE via ToUIMessageStream(). Call Wait() or use blocking accessors
// to wait for completion.
func StreamText(ctx context.Context, model provider.LanguageModel, opts ...StreamOption) *StreamTextResult {
	cfg := buildStreamConfig(opts)
	return streamTextWithConfig(ctx, model, cfg)
}

func streamTextWithConfig(ctx context.Context, model provider.LanguageModel, cfg *streamConfig) *StreamTextResult {
	result := &StreamTextResult{
		fullStream: make(chan TextStreamPart, defaultStreamBuffer),
		done:       make(chan struct{}),
		toolTypes:  make(map[string]UserToolType, len(cfg.tools)),
	}

	for name, tool := range cfg.tools {
		result.toolTypes[name] = tool.Type
	}

	result.partialOutputStream = newLosslessStream[json.RawMessage]()
	result.elementStream = newLosslessStream[json.RawMessage]()
	if cfg.output == nil {
		result.partialOutputStream.close()
		result.elementStream.close()
	}

	go result.run(ctx, model, cfg)
	return result
}

type losslessStream[T any] struct {
	mu     sync.Mutex
	ready  *sync.Cond
	queue  []T
	output chan T
	closed bool
	done   chan struct{}
	start  sync.Once
}

func newLosslessStream[T any]() *losslessStream[T] {
	stream := &losslessStream[T]{output: make(chan T, defaultStreamBuffer), done: make(chan struct{})}
	stream.ready = sync.NewCond(&stream.mu)
	return stream
}

func (s *losslessStream[T]) send(value T) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.queue = append(s.queue, value)
	s.ready.Signal()
	s.mu.Unlock()
}

func (s *losslessStream[T]) close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	s.ready.Broadcast()
	s.mu.Unlock()
}

func (s *losslessStream[T]) stream() <-chan T {
	s.start.Do(func() {
		s.mu.Lock()
		if s.closed && len(s.queue) == 0 {
			close(s.output)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		go func() {
			defer close(s.output)
			for {
				s.mu.Lock()
				for len(s.queue) == 0 && !s.closed {
					s.ready.Wait()
				}
				if len(s.queue) == 0 {
					s.mu.Unlock()
					return
				}
				next := s.queue[0]
				var zero T
				s.queue[0] = zero
				s.queue = s.queue[1:]
				s.mu.Unlock()

				s.output <- next
			}
		}()
	})
	return s.output
}

// consumeStream claims exclusive read access to the internal stream channel.
// The first call returns the live channel; subsequent calls return a closed
// (empty) channel. This prevents multiple consumers from splitting events.
func (r *StreamTextResult) consumeStream() <-chan TextStreamPart {
	if !r.consumed.CompareAndSwap(false, true) {
		ch := make(chan TextStreamPart)
		close(ch)
		return ch
	}
	return r.fullStream
}

// FullStream returns a channel of TextStreamPart events.
// The channel is closed when the stream completes.
// Only one consumer may read the stream; a second call to FullStream or
// ToUIMessageStream returns a closed (empty) channel.
func (r *StreamTextResult) FullStream() <-chan TextStreamPart {
	return r.consumeStream()
}

// Stream returns a channel of TextStreamPart events.
func (r *StreamTextResult) Stream() <-chan TextStreamPart {
	return r.FullStream()
}

// ToUIMessageStream converts the internal event stream to UIMessageChunk
// events suitable for SSE output to @ai-sdk/react hooks.
func (r *StreamTextResult) ToUIMessageStream(opts ...UIMessageStreamOption) <-chan UIMessageChunk {
	cfg := buildUIMessageStreamConfig(opts)
	cfg.toolTypes = r.toolTypes
	cfg = cfg.withCallbackHistorySnapshot()
	out := make(chan UIMessageChunk, defaultStreamBuffer)
	go func() {
		defer close(out)

		messageID := responseUIMessageID(cfg)
		assembly := cfg.newCallbackAssembly(messageID)
		invalidToolCallIDs := make(map[string]struct{})
		for part := range r.consumeStream() {
			metadata := messageMetadataForPart(part, cfg)
			var chunks []UIMessageChunk
			if !isInvalidToolCallError(part, invalidToolCallIDs) {
				chunks = translateToChunksWithMetadata(part, cfg, metadata)
			}
			if metadata != nil && !isStreamMessageMetadataCarrier(part) {
				metadataChunk := UIMessageChunk{Type: ChunkMessageMetadata, MessageMetadata: metadata}
				switch part.(type) {
				case StreamFinishStep:
					chunks = append([]UIMessageChunk{metadataChunk}, chunks...)
				default:
					chunks = append(chunks, metadataChunk)
				}
			}
			for _, chunk := range chunks {
				if chunk.Type == ChunkStart && messageID != "" && chunk.MessageID == "" {
					chunk.MessageID = messageID
				}
				if !shouldSendChunk(chunk, cfg) {
					continue
				}
				assembly.beforeForward(chunk, cfg)
				out <- chunk
			}
		}
		assembly.finish(cfg)
	}()
	return out
}

func responseUIMessageID(cfg uiMessageStreamConfig) string {
	if last := lastOriginalAssistantMessage(cfg); last != nil {
		return last.ID
	}
	if !cfg.hasOriginalMessages {
		if cfg.generateMessageID != nil {
			return cfg.generateMessageID()
		}
		return ""
	}
	genID := cfg.generateMessageID
	if genID == nil {
		genID = GenerateID
	}
	return genID()
}

func lastOriginalAssistantMessage(cfg uiMessageStreamConfig) *UIMessage {
	if !cfg.hasOriginalMessages || len(cfg.originalMessages) == 0 {
		return nil
	}
	last := cfg.originalMessages[len(cfg.originalMessages)-1]
	if last.Role != RoleAssistant {
		return nil
	}
	return &last
}

func messageMetadataForPart(part TextStreamPart, cfg uiMessageStreamConfig) json.RawMessage {
	if cfg.messageMetadata == nil {
		return nil
	}
	return cfg.messageMetadata(part)
}

func isStreamMessageMetadataCarrier(part TextStreamPart) bool {
	switch part.(type) {
	case StreamStart, StreamFinish:
		return true
	default:
		return false
	}
}

func translateToChunks(part TextStreamPart, cfg uiMessageStreamConfig) []UIMessageChunk {
	return translateToChunksWithMetadata(part, cfg, messageMetadataForPart(part, cfg))
}

func translateToChunksWithMetadata(part TextStreamPart, cfg uiMessageStreamConfig, metadata json.RawMessage) []UIMessageChunk {
	switch p := part.(type) {
	case StreamStart:
		c := UIMessageChunk{Type: ChunkStart}
		if metadata != nil {
			c.MessageMetadata = metadata
		}
		return []UIMessageChunk{c}
	case StreamStartStep:
		return []UIMessageChunk{{Type: ChunkStartStep}}
	case StreamFinishStep:
		return []UIMessageChunk{{Type: ChunkFinishStep}}
	case StreamFinish:
		c := UIMessageChunk{Type: ChunkFinish}
		if p.FinishReason.Unified != "" {
			c.FinishReason = string(p.FinishReason.Unified)
		}
		if metadata != nil {
			c.MessageMetadata = metadata
		}
		return []UIMessageChunk{c}
	case StreamAbort:
		return []UIMessageChunk{{Type: ChunkAbort, Reason: p.Reason}}
	case StreamTextStart:
		return []UIMessageChunk{{Type: ChunkTextStart, ID: p.ID, ProviderMetadata: p.ProviderMetadata}}
	case StreamTextDelta:
		return []UIMessageChunk{{Type: ChunkTextDelta, ID: p.ID, Delta: p.Text, ProviderMetadata: p.ProviderMetadata}}
	case StreamTextEnd:
		return []UIMessageChunk{{Type: ChunkTextEnd, ID: p.ID, Citations: p.Citations, ProviderMetadata: p.ProviderMetadata}}
	case StreamReasoningStart:
		return []UIMessageChunk{{Type: ChunkReasoningStart, ID: p.ID, ProviderMetadata: p.ProviderMetadata}}
	case StreamReasoningDelta:
		return []UIMessageChunk{{Type: ChunkReasoningDelta, ID: p.ID, Delta: p.Text, ProviderMetadata: p.ProviderMetadata}}
	case StreamReasoningEnd:
		return []UIMessageChunk{{Type: ChunkReasoningEnd, ID: p.ID, ProviderMetadata: p.ProviderMetadata}}
	case StreamToolInputStart:
		dynamic := uiToolDynamic(p.ToolName, p.Dynamic, cfg.toolTypes)
		return []UIMessageChunk{{Type: ChunkToolInputStart, ToolCallID: p.ID, ToolName: p.ToolName, InputEncoding: p.InputEncoding, ProviderExecuted: p.ProviderExecuted, Dynamic: dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata, ToolMetadata: toolMetadataFromProviderMetadata(p.ProviderMetadata)}}
	case StreamToolInputDelta:
		return []UIMessageChunk{{Type: ChunkToolInputDelta, ToolCallID: p.ID, InputTextDelta: p.Delta}}
	case StreamToolInputEnd:
		return nil // not sent to wire
	case StreamToolCall:
		dynamic := uiToolDynamic(p.ToolName, p.Dynamic, cfg.toolTypes)
		if p.Invalid {
			errText := toolErrorText(p.Error, cfg)
			if p.ProviderExecuted {
				errText = errorText(p.Error, cfg)
			}
			return []UIMessageChunk{{Type: ChunkToolInputError, ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, ErrorText: errText, ProviderExecuted: p.ProviderExecuted, Dynamic: dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata, ToolMetadata: toolMetadataFromProviderMetadata(p.ProviderMetadata)}}
		}
		return []UIMessageChunk{{Type: ChunkToolInputAvailable, ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, ProviderExecuted: p.ProviderExecuted, Dynamic: dynamic, Title: p.Title, ProviderMetadata: p.ProviderMetadata, ToolMetadata: toolMetadataFromProviderMetadata(p.ProviderMetadata)}}
	case StreamToolApprovalRequest:
		return []UIMessageChunk{{Type: ChunkToolApprovalRequest, ApprovalID: p.ApprovalID, ToolCallID: p.ToolCallID, IsAutomatic: p.IsAutomatic, Signature: p.Signature, Reason: p.Reason}}
	case StreamToolApprovalResponse:
		approved := p.Approved
		return []UIMessageChunk{{Type: ChunkToolApprovalResponse, ApprovalID: p.ApprovalID, Approved: approved, Reason: p.Reason, ProviderExecuted: p.ProviderExecuted, ProviderMetadata: p.ProviderMetadata}}
	case StreamToolOutputDenied:
		return []UIMessageChunk{{Type: ChunkToolOutputDenied, ToolCallID: p.ToolCallID}}
	case StreamToolResult:
		return []UIMessageChunk{{Type: ChunkToolOutputAvailable, ToolCallID: p.ToolCallID, Output: p.Output, ProviderExecuted: p.ProviderExecuted, Dynamic: uiToolDynamic(p.ToolName, p.Dynamic, cfg.toolTypes), Preliminary: p.Preliminary, ProviderMetadata: p.ProviderMetadata}}
	case StreamToolError:
		errText := toolErrorText(p.Error, cfg)
		if p.ProviderExecuted {
			errText = p.Error.Error()
		}
		dynamic := uiToolDynamic(p.ToolName, p.Dynamic, cfg.toolTypes)
		return []UIMessageChunk{{Type: ChunkToolOutputError, ToolCallID: p.ToolCallID, ErrorText: errText, ProviderExecuted: p.ProviderExecuted, Dynamic: dynamic, ProviderMetadata: p.ProviderMetadata}}
	case StreamSource:
		src := p.Source
		if src.SourceType == provider.SourceTypeURL {
			return []UIMessageChunk{{Type: ChunkSourceURL, SourceID: src.ID, URL: src.URL, Title: src.Title, ProviderMetadata: src.ProviderMetadata}}
		}
		return []UIMessageChunk{{Type: ChunkSourceDocument, SourceID: src.ID, MediaType: src.MediaType, Title: src.Title, Filename: src.Filename, ProviderMetadata: src.ProviderMetadata}}
	case StreamFile:
		return []UIMessageChunk{{Type: ChunkFile, URL: p.File.DataURL(), MediaType: p.File.MediaType, ProviderMetadata: p.ProviderMetadata}}
	case StreamReasoningFile:
		return []UIMessageChunk{{Type: ChunkReasoningFile, URL: p.File.DataURL(), MediaType: p.File.MediaType, ProviderMetadata: p.ProviderMetadata}}
	case StreamError:
		return []UIMessageChunk{{Type: ChunkError, ErrorText: errorText(p.Error, cfg)}}
	case StreamPing, StreamRaw:
		return nil // not sent to wire
	case StreamCustom:
		return []UIMessageChunk{{Type: ChunkCustom, Kind: p.Kind, ProviderMetadata: p.ProviderMetadata}}
	default:
		return nil
	}
}

func errorText(err error, cfg uiMessageStreamConfig) string {
	if cfg.onError != nil {
		return cfg.onError(err)
	}
	return "An error occurred."
}

// toolErrorText returns the UI error text of a failed application tool call.
// Unless tool errors are redacted, it is the text the model receives as the
// tool result, so converting the UI message back keeps the history unchanged.
func toolErrorText(err error, cfg uiMessageStreamConfig) string {
	if sendOption(cfg.redactToolErrors, cfg.onError != nil) || err == nil {
		return errorText(err, cfg)
	}
	return err.Error()
}

// isInvalidToolCallError reports whether part is the tool error StreamText
// emits after an invalid application tool call so the model receives a tool
// result. Its tool-input-error chunk already reports the failure to the UI.
func isInvalidToolCallError(part TextStreamPart, invalidToolCallIDs map[string]struct{}) bool {
	switch p := part.(type) {
	case StreamToolCall:
		if p.Invalid && !p.ProviderExecuted {
			invalidToolCallIDs[p.ToolCallID] = struct{}{}
		}
	case StreamToolError:
		if _, invalid := invalidToolCallIDs[p.ToolCallID]; invalid && !p.ProviderExecuted {
			delete(invalidToolCallIDs, p.ToolCallID)
			return true
		}
	}
	return false
}

func toolMetadataFromProviderMetadata(meta provider.ProviderMetadata) json.RawMessage {
	if len(meta) == 0 {
		return nil
	}
	raw, ok := meta["toolMetadata"]
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

func buildRetryConfig(cfg *baseConfig) retryConfig {
	rc := defaultRetryConfig
	if cfg.maxRetries != nil {
		v := *cfg.maxRetries
		if v < 0 {
			v = 0
		}
		rc.maxRetries = v
	}
	if cfg.retryInitDelay > 0 {
		rc.initialDelayMs = cfg.retryInitDelay
	}
	if cfg.retryBackoff > 0 {
		rc.backoffFactor = cfg.retryBackoff
	}
	return rc
}

func (r *StreamTextResult) run(ctx context.Context, model provider.LanguageModel, cfg *streamConfig) {
	defer close(r.fullStream)
	defer close(r.done)
	if cfg.output != nil {
		defer r.partialOutputStream.close()
		defer r.elementStream.close()
	}

	if cfg.timeout.Total > 0 {
		var totalCancel context.CancelFunc
		ctx, totalCancel = context.WithTimeout(ctx, cfg.timeout.Total)
		defer totalCancel()
	}

	callerContext := ctx
	var opCancel context.CancelFunc
	ctx, opCancel = context.WithCancel(ctx)
	defer opCancel()
	// The total, step, first-chunk and chunk timeouts all cancel this context
	// rather than the caller's, so emit has to watch it to release a run those
	// timeouts abort.
	r.ctxDone = ctx.Done()
	cancelOnSourceTimeout := opCancel
	var transforms *streamTransforms
	if len(cfg.transforms) > 0 {
		streamCtx := ctx
		var cancelSource context.CancelFunc
		ctx, cancelSource = context.WithCancel(streamCtx)
		defer cancelSource()
		transforms = newStreamTransforms(streamCtx, cancelSource, r, cfg)
		r.transforms = transforms
		cancelOnSourceTimeout = func() { transforms.sourceGate.Do(opCancel) }
		defer transforms.cancelHooks()
		defer func() {
			if r.transforms != nil {
				if streamCtx.Err() != nil {
					r.abort(ctx, cfg, nil)
				} else if !transforms.flushed && (transforms.stopped || (transforms.err == nil && r.firstError == nil)) {
					r.finishTransformSource(ctx, cfg)
				}
			}
			r.transforms = nil
			if streamCtx.Err() != nil {
				return
			}
			if transforms.err != nil {
				r.totalUsage = aggregateUsage(r.steps)
				r.emitStreamError(transforms.err, cfg.onError)
				r.callOnChunk(cfg, StreamError{Error: transforms.err})
			} else if len(r.steps) == 0 {
				r.recordStreamError(ErrNoOutputGenerated)
			}
		}()
	}

	r.usedTextIDs = make(map[string]struct{})
	r.usedReasoningIDs = make(map[string]struct{})
	var initialHistoryErr error
	if transforms != nil {
		initialHistoryErr = cfg.preflightConversationRoles()
	}
	r.emit(StreamStart{})
	if transforms != nil && ctx.Err() != nil {
		if transforms.stopped && transforms.ctx.Err() == nil && initialHistoryErr != nil {
			r.recordStreamError(initialHistoryErr)
		}
		r.finishTransformSource(ctx, cfg)
		return
	}

	if cfg.onStart != nil {
		cfg.onStart(OnStartState{})
	}

	if cfg.toolCallConcurrency != nil && *cfg.toolCallConcurrency < 1 {
		r.emitInvocationError(fmt.Errorf("aisdk: toolCallConcurrency must be >= 1, got %d", *cfg.toolCallConcurrency), cfg.onError)
		return
	}
	if err := validateToolRoutes(cfg.tools, cfg.toolRoutes); err != nil {
		r.emitInvocationError(err, cfg.onError)
		return
	}
	if err := validateToolExecutors(cfg.tools); err != nil {
		r.emitInvocationError(err, cfg.onError)
		return
	}

	toolSearch, err := newToolSearchState(cfg.tools, cfg.toolRoutes)
	if err != nil {
		r.emitInvocationError(err, cfg.onError)
		return
	}

	// Convert messages
	var msgs []provider.Message
	if cfg.modelMessages != nil {
		msgs = slices.Clone(cfg.modelMessages)
	} else if cfg.messages != nil {
		var err error
		msgs, err = ConvertToModelMessages(cfg.messages, WithTools(cfg.tools))
		if err != nil {
			r.emitInvocationError(err, cfg.onError)
			return
		}
	}

	if err := cfg.validateConversationMessages(msgs); err != nil {
		r.emitInvocationError(err, cfg.onError)
		return
	}
	initialMessages := cloneMessages(msgs)

	// Prepend system messages
	if len(cfg.system) > 0 {
		sysMsgs := systemToMessages(cfg.system)
		msgs = append(sysMsgs, msgs...)
	}

	preApprovalMessageCount := len(msgs)
	msgs, err = r.resolveToolApprovals(ctx, cfg, msgs)
	if err != nil {
		r.emitInvocationError(err, cfg.onError)
		return
	}
	r.mu.Lock()
	r.initialResponseMessages = cloneMessages(msgs[preApprovalMessageCount:])
	r.mu.Unlock()
	if ctx.Err() != nil {
		if transforms != nil {
			r.finishTransformSource(ctx, cfg)
		} else {
			r.abort(ctx, cfg, nil)
		}
		return
	}

	// Stop conditions default
	stopWhen := cfg.stopWhen
	if len(stopWhen) == 0 {
		stopWhen = []StopCondition{StepCountIs(1)}
	}

	retryCfg := buildRetryConfig(&cfg.baseConfig)
	currentRuntimeContext := cfg.runtimeContext

	for {
		stepNum := len(r.steps)
		currentModel := model
		currentMsgs := msgs
		var messagesFromStep bool
		toolChoice := cfg.toolChoice
		activeTools := cfg.activeTools
		activeToolsSet := cfg.activeToolsSet
		providerOpts := cfg.providerOptions
		maxOutputTokens := cfg.maxOutputTokens
		var maxOutputTokensFromStep bool
		temperature := cfg.temperature
		topP := cfg.topP
		topK := cfg.topK
		presencePenalty := cfg.presencePenalty
		frequencyPenalty := cfg.frequencyPenalty
		stopSequences := cfg.stopSequences
		seed := cfg.seed
		reasoning := provider.ReasoningProviderDefault
		if cfg.reasoning != nil {
			reasoning = *cfg.reasoning
		}
		stepContext := currentRuntimeContext

		// PrepareStep
		if cfg.prepareStep != nil {
			result, err := cfg.prepareStep(PrepareStepState{
				Steps:            r.steps,
				StepNumber:       stepNum,
				Model:            currentModel,
				Messages:         slices.Clone(currentMsgs),
				InitialMessages:  initialMessages,
				ResponseMessages: collectResponseMessages(r.initialResponseMessages, r.steps),
				Context:          currentRuntimeContext,
			})
			if err != nil {
				if ctx.Err() != nil {
					r.abort(ctx, cfg, err)
					return
				}
				if callerContext.Err() != nil {
					r.abort(callerContext, cfg, err)
					return
				}
				r.emitError(err, cfg.onError)
				return
			}
			if result != nil {
				if result.Model != nil {
					currentModel = result.Model
				}
				if result.Messages != nil {
					messagesFromStep = true
					currentMsgs = slices.Clone(result.Messages)
					if err := cfg.validateConversationMessages(currentMsgs); err != nil {
						r.emitError(err, cfg.onError)
						return
					}
				} else if result.System != nil {
					sysMsgs := systemToMessages(result.System)
					var nonSys []provider.Message
					for _, m := range currentMsgs {
						if m.Role != provider.RoleSystem {
							nonSys = append(nonSys, m)
						}
					}
					currentMsgs = append(sysMsgs, nonSys...)
				}
				if result.ToolChoice != nil {
					toolChoice = result.ToolChoice
				}
				if result.ActiveTools != nil {
					activeTools = result.ActiveTools
					activeToolsSet = true
				}
				if result.ProviderOptions != nil {
					providerOpts, err = provideroptions.MergeRaw(providerOpts, result.ProviderOptions)
					if err != nil {
						r.emitError(fmt.Errorf("aisdk: merging prepareStep provider options: %w", err), cfg.onError)
						return
					}
				}
				if result.MaxOutputTokens != nil {
					maxOutputTokens = result.MaxOutputTokens
					maxOutputTokensFromStep = true
				}
				if result.Temperature != nil {
					temperature = result.Temperature
				}
				if result.TopP != nil {
					topP = result.TopP
				}
				if result.TopK != nil {
					topK = result.TopK
				}
				if result.PresencePenalty != nil {
					presencePenalty = result.PresencePenalty
				}
				if result.FrequencyPenalty != nil {
					frequencyPenalty = result.FrequencyPenalty
				}
				if result.StopSequences != nil {
					stopSequences = result.StopSequences
				}
				if result.Seed != nil {
					seed = result.Seed
				}
				if result.Reasoning != nil {
					reasoning = *result.Reasoning
				}
				if result.Context != nil {
					currentRuntimeContext = result.Context
					stepContext = currentRuntimeContext
				}
			}
		}

		if maxOutputTokens != nil && *maxOutputTokens < 1 {
			err := errors.New("aisdk: maxOutputTokens must be >= 1")
			if maxOutputTokensFromStep {
				r.emitError(err, cfg.onError)
			} else {
				r.emitInvocationError(err, cfg.onError)
			}
			return
		}

		stepModel := StepModel{
			Provider: currentModel.Provider(),
			ModelID:  currentModel.ModelID(),
		}

		if cfg.onStepStart != nil {
			cfg.onStepStart(OnStepStartState{StepNumber: stepNum, Model: stepModel})
		}

		// Build provider tools (sorted for deterministic order)
		stepTools := toolSearch.prepare(cfg.tools, activeTools, activeToolsSet, stepContext)
		stepTools = resolveToolDescriptions(stepTools, stepContext)
		executionTools, modelTools, callerMessages := prepareToolsForCallers(stepTools, cfg.toolRoutes)
		modelTools = resolveToolDescriptions(modelTools, stepContext)
		if err := validateToolExecutors(executionTools); err != nil {
			r.emitInvocationError(err, cfg.onError)
			return
		}
		currentMsgs = appendToolCallerMessages(currentMsgs, callerMessages)
		provTools, toolWarnings := toolSetToProviderTools(modelTools)
		r.allWarnings = append(r.allWarnings, toolWarnings...)
		if cfg.toolRoutes == nil && activeToolsSet && len(provTools) == 0 {
			provTools = nil
		}
		if toolChoice == nil {
			auto := provider.ToolChoice{Type: provider.ToolChoiceAuto}
			toolChoice = &auto
		}

		responseFormat := cfg.responseFormat
		if cfg.output != nil {
			responseFormat = cfg.output.ResponseFormat()
		}

		stepRequest := RequestMetadata{Messages: cfg.include.requestMessages(currentMsgs)}
		providerPrompt, err := sanitizePromptForProvider(currentMsgs)
		if err != nil {
			if messagesFromStep {
				r.emitError(err, cfg.onError)
			} else {
				r.emitInvocationError(err, cfg.onError)
			}
			return
		}

		callOpts := provider.CallOptions{
			Prompt:           providerPrompt,
			Tools:            provTools,
			ToolChoice:       toolChoice,
			MaxOutputTokens:  maxOutputTokens,
			Temperature:      temperature,
			TopP:             topP,
			TopK:             topK,
			PresencePenalty:  presencePenalty,
			FrequencyPenalty: frequencyPenalty,
			StopSequences:    stopSequences,
			ResponseFormat:   responseFormat,
			Seed:             seed,
			Reasoning:        reasoning,
			IncludeRawChunks: cfg.includeRawChunks,
			Headers:          cfg.headers,
			ProviderOptions:  providerOpts,
		}

		// Step timeout fires opCancel, which permanently aborts the entire
		// operation (not just this step). Retry backoff delays also consume
		// this budget, matching upstream's shared AbortController semantics.
		var stepTimer *time.Timer
		if cfg.timeout.Step > 0 {
			stepTimer = time.AfterFunc(cfg.timeout.Step, cancelOnSourceTimeout)
		}

		streamResult, err := retryWithExponentialBackoff(ctx, retryCfg, func() (*provider.StreamResult, error) {
			return currentModel.DoStream(ctx, callOpts)
		})
		if err != nil {
			if stepTimer != nil {
				stepTimer.Stop()
			}
			if ctx.Err() != nil {
				r.abort(ctx, cfg, err)
				return
			}
			r.emitStreamError(err, cfg.onError)
			return
		}

		stepCfg := *cfg
		stepCfg.tools = executionTools
		stepCfg.toolChoice = toolChoice
		providerResultTools := executionTools
		if toolSearch == nil && cfg.toolRoutes == nil {
			providerResultTools = cfg.tools
		}
		if transforms != nil {
			transforms.projection = newTransformedStep()
		}
		step, outcome, err := r.processStep(ctx, stepNum, stepModel, streamResult, &stepCfg, providerResultTools, stepContext, currentMsgs, stepRequest, cancelOnSourceTimeout)
		if stepTimer != nil {
			stepTimer.Stop()
		}
		recorded, completed := step.StepResult, outcome.completed
		if transforms != nil && err == nil {
			recorded, completed, err = transforms.endStep(step, outcome, providerResultTools)
			if transforms.ctx.Err() == nil {
				if outcome.confirmedFailure {
					r.recordStreamError(outcome.failure)
				}
				if err != nil {
					transforms.fail(err)
					return
				}
			}
		}
		transformStopped := transforms != nil && transforms.stopped && transforms.ctx.Err() == nil
		if err != nil && (ctx.Err() == nil || transformStopped) {
			r.emitInvocationError(err, cfg.onError)
			return
		}
		if transformStopped && !outcome.confirmedFailure {
			outcome.failure = nil
		}
		if transformStopped && !completed && len(r.steps) == 0 {
			return
		}

		// Mid-stream cancellation: the context was canceled while reading
		// the provider stream. Fire onAbort but not onFinish, matching
		// upstream, while keeping completed steps and their usage on the result.
		if ctx.Err() != nil && !transformStopped {
			if completed {
				r.recordStep(cfg, recorded, nil)
			}
			r.abort(ctx, cfg, nil)
			return
		}

		if !transformStopped && !outcome.terminated && !outcome.hasOutput {
			r.emitStreamError(fmt.Errorf("%w: model stream ended without a finish chunk", ErrNoOutputGenerated), cfg.onError)
			return
		}

		if !transformStopped || completed {
			r.recordStep(cfg, recorded, outcome.failure)
			if transforms != nil {
				transforms.sourceUsage = addUsage(transforms.sourceUsage, step.Usage)
			}
		} else {
			recorded = *r.lastStep
		}
		if transforms != nil && transforms.ctx.Err() != nil {
			r.abort(ctx, cfg, nil)
			return
		}

		// Check if we should continue — only count client (non-provider-executed)
		// tool calls. Server-side tool calls (code_execution, web_search, etc.)
		// are fully resolved within the same API response and do not require a
		// follow-up request.
		hasClientToolCalls := false
		hasUnresolvedClientToolCalls := false
		toolResultsByID := make(map[string]bool, len(step.toolOutcomes))
		for _, tr := range step.toolOutcomes {
			toolResultsByID[tr.ToolCallID] = true
		}
		for _, tc := range step.ToolCalls {
			if !tc.ProviderExecuted {
				hasClientToolCalls = true
				if !toolResultsByID[tc.ToolCallID] {
					hasUnresolvedClientToolCalls = true
				}
			}
		}

		stopped := false
		for _, cond := range stopWhen {
			if cond(StopConditionState{Steps: r.steps}) {
				stopped = true
				break
			}
		}

		interrupted := step.FinishReason.Unified == provider.FinishReasonInterrupted
		if transformStopped || interrupted || outcome.failure != nil || !hasClientToolCalls || stopped || hasUnresolvedClientToolCalls {
			r.finishRun(ctx, cfg, recorded, &step.FinishReason)
			return
		}

		if transforms == nil {
			msgs = appendToolResults(currentMsgs, step.StepResult, step.toolOutcomes)
		} else {
			msgs = append(slices.Clone(currentMsgs), recorded.Response.Messages...)
		}
	}
}

func (r *StreamTextResult) finishTransformSource(ctx context.Context, cfg *streamConfig) {
	p := r.transforms
	p.flush()
	if p.ctx.Err() != nil {
		r.abort(ctx, cfg, nil)
	} else if p.err == nil && r.lastStep != nil {
		r.finishRun(ctx, cfg, *r.lastStep, nil)
	}
}

func (r *StreamTextResult) finishRun(ctx context.Context, cfg *streamConfig, recorded StepResult, sourceReason *provider.FinishReason) {
	if cfg.output != nil && (cfg.parseOutputOnAllFinishes || recorded.FinishReason.Unified == provider.FinishReasonStop ||
		(recorded.FinishReason.Unified != provider.FinishReasonToolCalls && recorded.Text != "")) {
		outputVal, outputErr := cfg.output.ParseComplete(recorded.Text)
		if outputErr != nil && cfg.repairText != nil && errors.Is(outputErr, ErrNoObjectGenerated) && errors.Is(outputErr, ErrInvalidOutputText) {
			repaired, accepted, repairErr := cfg.repairText(recorded.Text, outputErr)
			switch {
			case repairErr != nil:
				outputErr = repairErr
			case accepted:
				outputVal, outputErr = cfg.output.ParseComplete(repaired)
			}
		}
		r.mu.Lock()
		r.outputValue = outputVal
		r.outputErr = outputErr
		r.mu.Unlock()
	}

	var finish *StreamFinish
	if p := r.transforms; p != nil {
		var sourceFinish *StreamFinish
		if sourceReason != nil {
			sourceUsage := p.sourceUsage
			sourceFinish = &StreamFinish{FinishReason: *sourceReason, TotalUsage: &sourceUsage}
		}
		finish = p.finish(sourceFinish)
		if p.ctx.Err() != nil {
			r.abort(ctx, cfg, nil)
			return
		}
		if p.err != nil {
			return
		}
		if finish != nil && cfg.onChunk != nil {
			cfg.onChunk(OnChunkState{Chunk: *finish})
			if p.ctx.Err() != nil {
				r.abort(ctx, cfg, nil)
				return
			}
		}
		r.transformedFinish = finish
		if finish == nil {
			usage := aggregateUsage(nil)
			r.transformedFinish = &StreamFinish{FinishReason: provider.FinishReason{Unified: provider.FinishReasonOther}, TotalUsage: &usage}
		}
		r.totalUsage = *r.transformedFinish.TotalUsage
		r.transforms = nil
	} else {
		r.totalUsage = aggregateUsage(r.steps)
		usage := r.totalUsage
		finish = &StreamFinish{FinishReason: recorded.FinishReason, TotalUsage: &usage}
	}
	if cfg.onFinish != nil {
		cfg.onFinish(r.finishState())
	}
	if finish != nil {
		r.publish(*finish)
	}
}

func (r *StreamTextResult) recordStep(cfg *streamConfig, step StepResult, failure error) {
	r.mu.Lock()
	r.steps = append(r.steps, step)
	r.lastStep = &r.steps[len(r.steps)-1]
	r.lastResponse = step.Response
	r.provMeta = step.ProviderMetadata
	r.allWarnings = append(r.allWarnings, step.Warnings...)
	if failure != nil && r.firstError == nil {
		r.firstError = failure
	}
	r.mu.Unlock()
	if cfg.onStepFinish != nil {
		cfg.onStepFinish(OnStepFinishState{StepResult: step})
	}
}

func remapStreamPartID(part provider.StreamPart, active map[string]string, used map[string]struct{}, cfg *streamConfig) string {
	id := part.ID
	switch part.Type {
	case provider.PartTextStart, provider.PartReasoningStart:
		if _, exists := used[id]; exists {
			generated := generateConfigID(cfg)
			id = generated
			for suffix := 1; ; suffix++ {
				if _, exists := used[id]; !exists {
					break
				}
				id = fmt.Sprintf("%s-%d", generated, suffix)
			}
		}
		used[id] = struct{}{}
		active[part.ID] = id
	default:
		if mapped, exists := active[part.ID]; exists {
			id = mapped
		}
		if part.Type == provider.PartTextEnd || part.Type == provider.PartReasoningEnd {
			delete(active, part.ID)
		}
	}
	return id
}

type stepStreamOutcome struct {
	completed        bool
	terminated       bool
	hasOutput        bool
	confirmedFailure bool
	failure          error
}

type stepDraft struct {
	StepResult
	toolOutcomes []ToolResult
}

func (s *stepDraft) recordToolResult(result ToolResult) {
	s.toolOutcomes = append(s.toolOutcomes, result)
	s.ToolResults = append(s.ToolResults, result)
}

func (r *StreamTextResult) processStep(
	ctx context.Context,
	stepNum int,
	stepModel StepModel,
	streamResult *provider.StreamResult,
	cfg *streamConfig,
	providerResultTools ToolSet,
	stepContext any,
	currentMsgs []provider.Message,
	request RequestMetadata,
	opCancel context.CancelFunc,
) (stepDraft, stepStreamOutcome, error) {
	step := stepDraft{StepResult: StepResult{
		StepNumber: stepNum,
		StepType:   StepTypeInitial,
		Model:      stepModel,
		Request:    request,
	}}
	if stepNum > 0 {
		step.StepType = StepTypeToolResult
	}

	var started bool
	responseMeta := provider.ResponseMetadata{ID: generateConfigID(cfg), ModelID: stepModel.ModelID}
	var responseHeaders map[string]string
	// Step text joins each text block in the order it first appeared, as
	// upstream's step content does, rather than in delta arrival order.
	var textBlocks []*strings.Builder
	textBlockByID := make(map[string]*strings.Builder)
	textBlock := func(id string) *strings.Builder {
		block, ok := textBlockByID[id]
		if !ok {
			block = &strings.Builder{}
			textBlockByID[id] = block
			textBlocks = append(textBlocks, block)
		}
		return block
	}
	var reasoningBlocks []ReasoningOutput
	type activeReasoningBlock struct {
		text             strings.Builder
		providerMetadata provider.ProviderMetadata
		outputIndex      int
	}
	activeReasoning := make(map[string]*activeReasoningBlock)
	var completed bool
	var hasOutput bool
	var pendingError, nativeFailure, fatalError, lockedFailure error
	var pendingErrorAtFinish, sourceClosed bool
	withholdToolParts := cfg.toolChoice.Type == provider.ToolChoiceNone
	var sawWithheldToolCall bool
	toolNameByID := make(map[string]string)
	toolTitleByID := make(map[string]string)
	responseTextIndex := make(map[string]int)
	responseReasoningIndex := make(map[string]int)
	textPartIDs := make(map[string]string)
	reasoningPartIDs := make(map[string]string)

	var outputTextChunkID string
	var outputTextChunk strings.Builder
	var outputTextMeta provider.ProviderMetadata
	output := cfg.output
	transformed := r.transforms != nil
	if transformed {
		output = nil
	}
	r.lastPartialJSON = ""

	outputTimer := modelOutputTimer{cancel: opCancel}
	var outputWait time.Duration
	setOutputTimeout := outputTimer.reset
	if transformed {
		setOutputTimeout = func(timeout time.Duration) { outputWait = timeout }
	}
	if cfg.timeout.FirstChunk > 0 {
		setOutputTimeout(cfg.timeout.FirstChunk)
	}
	defer outputTimer.stop()

	// Read from provider stream with context cancellation support.
loop:
	for {
		var part provider.StreamPart
		var ok bool
		if transformed && outputWait > 0 {
			outputTimer.reset(outputWait)
		}
		select {
		case part, ok = <-streamResult.Stream:
			if transformed {
				outputWait = outputTimer.pause()
			}
			if ctx.Err() != nil {
				break loop
			}
			if !ok {
				sourceClosed = true
				break loop
			}
		case <-ctx.Done():
			break loop
		}

		// Withheld parts must not start a step, count as output, or satisfy or
		// extend content deadlines.
		if withholdToolParts {
			switch part.Type {
			case provider.PartToolCall:
				sawWithheldToolCall = true
				continue
			case provider.PartToolInputStart, provider.PartToolInputDelta, provider.PartToolInputEnd,
				provider.PartToolResult, provider.PartToolApprovalRequest:
				continue
			}
		}

		if part.Type == provider.PartStreamStart {
			step.Warnings = part.Warnings
			continue
		}
		if part.Type == provider.PartFinish || part.Type == provider.PartError {
			outputTimer.stop()
			outputWait = 0
		}
		if isSemanticOutputStreamPart(part) {
			if cfg.timeout.Chunk > 0 || (!hasOutput && cfg.timeout.FirstChunk > 0) {
				setOutputTimeout(cfg.timeout.Chunk)
				if ctx.Err() != nil {
					break loop
				}
			}
			hasOutput = true
		}

		if !started {
			started = true
			if cfg.include != nil && cfg.include.RequestBody && streamResult.Request != nil && len(streamResult.Request.Body) > 0 {
				step.Request.Body = streamResult.Request.Body
			}
			r.emit(StreamStartStep{Warnings: step.Warnings, Request: step.Request.forStepStart()})
			if r.transforms != nil && ctx.Err() != nil {
				break loop
			}
		}

		switch part.Type {
		case provider.PartTextStart, provider.PartTextDelta, provider.PartTextEnd:
			part.ID = remapStreamPartID(part, textPartIDs, r.usedTextIDs, cfg)
			if output != nil && outputTextChunkID == "" {
				outputTextChunkID = part.ID
			}
		case provider.PartReasoningStart, provider.PartReasoningDelta, provider.PartReasoningEnd:
			part.ID = remapStreamPartID(part, reasoningPartIDs, r.usedReasoningIDs, cfg)
		}

		var processingErr error
		switch part.Type {
		case provider.PartTextStart:
			responseTextIndex[part.ID] = len(step.responseContent)
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeText,
				ProviderOptions: providerMetadataToOptions(part.ProviderMetadata),
			})
			textBlock(part.ID)
			tsp := StreamTextStart{ID: part.ID, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartTextDelta:
			if idx, ok := responseTextIndex[part.ID]; ok {
				step.responseContent[idx].Text += part.Delta
				if part.ProviderMetadata != nil {
					step.responseContent[idx].ProviderOptions = providerMetadataToOptions(part.ProviderMetadata)
				}
			}
			block := textBlock(part.ID)
			block.WriteString(part.Delta)

			if output != nil {
				if part.ID != outputTextChunkID {
					tsp := StreamTextDelta{ID: part.ID, Text: part.Delta, ProviderMetadata: part.ProviderMetadata}
					r.emit(tsp)
					r.callOnChunk(cfg, tsp)
					continue
				}
				outputTextChunk.WriteString(part.Delta)
				if part.ProviderMetadata != nil {
					outputTextMeta = part.ProviderMetadata
				}
				if part.Delta == "" && part.ProviderMetadata != nil {
					tsp := StreamTextDelta{ID: part.ID, ProviderMetadata: part.ProviderMetadata}
					r.emit(tsp)
					r.callOnChunk(cfg, tsp)
					continue
				}
				if r.emitPartialOutput(output, block.String()) {
					tsp := StreamTextDelta{ID: outputTextChunkID, Text: outputTextChunk.String(), ProviderMetadata: outputTextMeta}
					r.emit(tsp)
					r.callOnChunk(cfg, tsp)
					outputTextChunk.Reset()
				}
			} else {
				tsp := StreamTextDelta{ID: part.ID, Text: part.Delta, ProviderMetadata: part.ProviderMetadata}
				r.emit(tsp)
				r.callOnChunk(cfg, tsp)
			}

		case provider.PartTextEnd:
			if output != nil && part.ID == outputTextChunkID && outputTextChunk.Len() > 0 {
				tsp := StreamTextDelta{ID: outputTextChunkID, Text: outputTextChunk.String(), ProviderMetadata: outputTextMeta}
				r.emit(tsp)
				r.callOnChunk(cfg, tsp)
				outputTextChunk.Reset()
			}
			if idx, ok := responseTextIndex[part.ID]; ok {
				if part.ProviderMetadata != nil {
					step.responseContent[idx].ProviderOptions = providerMetadataToOptions(part.ProviderMetadata)
				}
				if part.Citations != nil {
					if step.responseCitations == nil {
						step.responseCitations = make(map[int][]provider.Citation)
					}
					step.responseCitations[idx] = cloneCitations(part.Citations)
				}
			}
			tsp := StreamTextEnd{ID: part.ID, Citations: part.Citations, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartReasoningStart:
			responseReasoningIndex[part.ID] = len(step.responseContent)
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeReasoning,
				ProviderOptions: providerMetadataToOptions(part.ProviderMetadata),
			})
			outputIndex := len(reasoningBlocks)
			reasoningBlocks = append(reasoningBlocks, ReasoningTextOutput{ProviderMetadata: part.ProviderMetadata})
			activeReasoning[part.ID] = &activeReasoningBlock{providerMetadata: part.ProviderMetadata, outputIndex: outputIndex}
			tsp := StreamReasoningStart{ID: part.ID, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartReasoningDelta:
			active := activeReasoning[part.ID]
			if active == nil {
				active = &activeReasoningBlock{outputIndex: len(reasoningBlocks)}
				reasoningBlocks = append(reasoningBlocks, ReasoningTextOutput{})
				activeReasoning[part.ID] = active
			}
			active.text.WriteString(part.Delta)
			if part.ProviderMetadata != nil {
				active.providerMetadata = part.ProviderMetadata
			}
			if idx, ok := responseReasoningIndex[part.ID]; ok {
				step.responseContent[idx].Text += part.Delta
				if active.providerMetadata != nil {
					step.responseContent[idx].ProviderOptions = providerMetadataToOptions(active.providerMetadata)
				}
			}
			tsp := StreamReasoningDelta{ID: part.ID, Text: part.Delta, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartReasoningEnd:
			active := activeReasoning[part.ID]
			if active == nil {
				active = &activeReasoningBlock{outputIndex: len(reasoningBlocks)}
				reasoningBlocks = append(reasoningBlocks, ReasoningTextOutput{})
			}
			if part.ProviderMetadata != nil {
				active.providerMetadata = part.ProviderMetadata
			}
			if idx, ok := responseReasoningIndex[part.ID]; ok {
				step.responseContent[idx].ProviderOptions = providerMetadataToOptions(active.providerMetadata)
			}
			reasoningBlocks[active.outputIndex] = ReasoningTextOutput{Text: active.text.String(), ProviderMetadata: active.providerMetadata}
			delete(activeReasoning, part.ID)
			tsp := StreamReasoningEnd{ID: part.ID, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartToolInputStart:
			toolNameByID[part.ID] = part.ToolName
			if part.Title != "" {
				toolTitleByID[part.ID] = part.Title
			}
			tsp := StreamToolInputStart{
				ID: part.ID, ToolName: part.ToolName, InputEncoding: part.InputEncoding,
				ProviderExecuted: part.ProviderExecuted, Dynamic: isInputStartDynamic(part.ToolName, part.Dynamic, cfg.tools),
				Title: part.Title, ProviderMetadata: part.ProviderMetadata,
			}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)
			if t, ok := cfg.tools[part.ToolName]; ok && t.OnInputStart != nil {
				t.OnInputStart(ToolExecutionOptions{ToolCallID: part.ID, Context: stepContext})
			}

		case provider.PartToolInputDelta:
			toolName := part.ToolName
			if toolName == "" {
				toolName = toolNameByID[part.ID]
			}
			tsp := StreamToolInputDelta{ID: part.ID, Delta: part.Delta, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)
			if t, ok := cfg.tools[toolName]; ok && t.OnInputDelta != nil {
				t.OnInputDelta(part.Delta, ToolExecutionOptions{ToolCallID: part.ID, Context: stepContext})
			}

		case provider.PartToolInputEnd:
			tsp := StreamToolInputEnd{ID: part.ID, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartToolCall:
			r.handleToolCall(part, &step, cfg, toolTitleByID, stepContext)
			if len(step.ToolCalls) > 0 {
				tc := step.ToolCalls[len(step.ToolCalls)-1]
				input := tc.Input
				if tc.Invalid && !isJSONObject(input) {
					input = json.RawMessage(`{}`)
				}
				step.responseContent = append(step.responseContent, provider.ContentPart{
					Type:             provider.ContentPartTypeToolCall,
					ToolCallID:       tc.ToolCallID,
					ToolName:         tc.ToolName,
					Input:            input,
					ProviderExecuted: tc.ProviderExecuted,
					ProviderOptions:  providerMetadataToOptions(tc.ProviderMetadata),
				})
			}

		case provider.PartToolResult:
			if err := r.handleToolResult(part, &step, cfg, providerResultTools); err != nil {
				processingErr = err
				break
			}
			preliminary := part.Preliminary != nil && *part.Preliminary
			if !preliminary && len(step.toolOutcomes) > 0 {
				tr := step.toolOutcomes[len(step.toolOutcomes)-1]
				if tr.ProviderExecuted && !tr.Preliminary {
					step.responseContent = append(step.responseContent, provider.ContentPart{
						Type:             provider.ContentPartTypeToolResult,
						ToolCallID:       tr.ToolCallID,
						ToolName:         tr.ToolName,
						Output:           toolResultOutput(tr),
						ProviderExecuted: true,
						ProviderOptions:  providerMetadataToOptions(tr.ProviderMetadata),
					})
				}
			}

		case provider.PartSource:
			if part.Source != nil {
				src := Source{
					SourceType:       part.Source.SourceType,
					ID:               part.Source.ID,
					URL:              part.Source.URL,
					Title:            part.Source.Title,
					MediaType:        part.Source.MediaType,
					Filename:         part.Source.Filename,
					ProviderMetadata: part.Source.ProviderMetadata,
				}
				step.Sources = append(step.Sources, src)
				step.responseContent = append(step.responseContent, provider.ContentPart{
					Type:            provider.ContentPartTypeSource,
					SourceType:      src.SourceType,
					ID:              src.ID,
					URL:             src.URL,
					Title:           src.Title,
					MediaType:       src.MediaType,
					Filename:        optionalInputFilename(src.Filename),
					ProviderOptions: providerMetadataToOptions(src.ProviderMetadata),
				})
				tsp := StreamSource{Source: src}
				r.emit(tsp)
				r.callOnChunk(cfg, tsp)
			}

		case provider.PartFile:
			gf, err := resolveGeneratedFile(ctx, part.Data, part.MediaType)
			if err != nil {
				processingErr = err
				break
			}
			step.Files = append(step.Files, gf)
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeFile,
				Data:            generatedFileData(gf),
				MediaType:       part.MediaType,
				ProviderOptions: providerMetadataToOptions(part.ProviderMetadata),
			})
			tsp := StreamFile{File: gf, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartReasoningFile:
			gf, err := resolveGeneratedFile(ctx, part.Data, part.MediaType)
			if err != nil {
				processingErr = err
				break
			}
			reasoningBlocks = append(reasoningBlocks, ReasoningFileOutput{File: gf, ProviderMetadata: part.ProviderMetadata})
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeReasoningFile,
				Data:            generatedFileData(gf),
				MediaType:       part.MediaType,
				ProviderOptions: providerMetadataToOptions(part.ProviderMetadata),
			})
			tsp := StreamReasoningFile{File: gf, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartResponseMeta:
			responseMeta = provider.ResponseMetadata{
				ID:        part.ResponseID,
				ModelID:   part.ModelID,
				Provider:  part.Provider,
				Timestamp: part.Timestamp,
			}
			responseHeaders = part.ResponseHeaders

		case provider.PartFinish:
			completed = true
			if part.Usage != nil {
				step.Usage = *part.Usage
			}
			if part.Disposition == provider.StreamNativeFailedFinish && nativeFailure == nil {
				nativeFailure = pendingError
			}
			if part.FinishReason != nil {
				step.FinishReason = *part.FinishReason
				if part.Disposition != provider.StreamNativeFailedFinish {
					switch part.FinishReason.Unified {
					case provider.FinishReasonStop, provider.FinishReasonLength, provider.FinishReasonContentFilter, provider.FinishReasonToolCalls, provider.FinishReasonOther:
						pendingError = nil
					}
				}
			}
			pendingErrorAtFinish = pendingError != nil
			step.ProviderMetadata = part.ProviderMetadata

		case provider.PartPing:
			tsp := StreamPing{}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)
		case provider.PartRaw:
			tsp := StreamRaw{RawValue: part.RawValue}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartToolApprovalRequest:
			// Providers only emit PartToolApprovalRequest for provider-executed
			// tool calls. We default ProviderExecuted to true and override from
			// the matching tool call (which should also be provider-executed)
			// so the captured ToolApprovalRequest mirrors the originating call.
			req := ToolApprovalRequest{
				ApprovalID:       part.ApprovalID,
				ToolCallID:       part.ToolCallID,
				ToolName:         part.ToolName,
				Signature:        part.Signature,
				ProviderExecuted: true,
				ProviderMetadata: part.ProviderMetadata,
			}
			for _, tc := range step.ToolCalls {
				if tc.ToolCallID == part.ToolCallID {
					req.ToolName = tc.ToolName
					req.Input = tc.Input
					req.Dynamic = tc.Dynamic
					req.Title = tc.Title
					req.ProviderExecuted = tc.ProviderExecuted
					break
				}
			}
			step.ToolApprovalRequests = append(step.ToolApprovalRequests, req)
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeToolApprovalRequest,
				ApprovalID:      req.ApprovalID,
				ToolCallID:      req.ToolCallID,
				ToolName:        req.ToolName,
				Signature:       req.Signature,
				IsAutomatic:     req.IsAutomatic,
				ProviderOptions: providerMetadataToOptions(req.ProviderMetadata),
			})
			tsp := StreamToolApprovalRequest(req)
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartCustom:
			step.responseContent = append(step.responseContent, provider.ContentPart{
				Type:            provider.ContentPartTypeCustom,
				Kind:            part.Kind,
				ProviderOptions: providerMetadataToOptions(part.ProviderMetadata),
			})
			tsp := StreamCustom{Kind: part.Kind, ProviderMetadata: part.ProviderMetadata}
			r.emit(tsp)
			r.callOnChunk(cfg, tsp)

		case provider.PartError:
			step.FinishReason.Unified = provider.FinishReasonError
			// Synthesize a non-retryable APICallError when a producer emits
			// a PartError without a populated APICallError. Wire boundaries
			// MUST always carry an *APICallError so the orchestration layer
			// can surface the error to consumers; a bare PartError means
			// "something failed but the producer did not specify what".
			partErr := part.APICallError
			if partErr == nil {
				partErr = provider.NewAPICallError(provider.APICallErrorOptions{
					Message: "PartError received without APICallError details (provider bug or wire decoding issue)",
				})
			}
			if pendingError == nil {
				pendingError = partErr
			}
			if fatalError == nil && part.Disposition == provider.StreamFatalFailure {
				fatalError = partErr
			}
			r.reportStreamError(cfg, partErr)
		}
		if processingErr != nil {
			if ctx.Err() != nil {
				break loop
			}
			if lockedFailure == nil && fatalError == nil && nativeFailure == nil {
				if !pendingErrorAtFinish {
					return step, stepStreamOutcome{hasOutput: hasOutput}, processingErr
				}
				lockedFailure = pendingError
			}
			r.reportStreamError(cfg, processingErr)
		}
	}

	outputTimer.stop()
	terminated := completed || pendingError != nil
	partialCompleted := !terminated && ctx.Err() == nil && hasOutput
	if output != nil && outputTextChunk.Len() > 0 && (completed || partialCompleted) {
		tsp := StreamTextDelta{ID: outputTextChunkID, Text: outputTextChunk.String(), ProviderMetadata: outputTextMeta}
		r.emit(tsp)
		r.callOnChunk(cfg, tsp)
	}

	var stepText strings.Builder
	for _, block := range textBlocks {
		stepText.WriteString(block.String())
	}
	step.Text = stepText.String()
	step.Reasoning = reasoningBlocks
	for _, output := range reasoningBlocks {
		if text, ok := output.(ReasoningTextOutput); ok {
			step.ReasoningText += text.Text
		}
	}

	if responseMeta.Timestamp.IsZero() {
		responseMeta.Timestamp = time.Now()
	}
	step.Response = ResponseMetadata{
		ResponseMetadata: responseMeta,
		Headers:          responseHeaders,
	}
	if partialCompleted {
		step.FinishReason = provider.FinishReason{Unified: provider.FinishReasonOther}
	}
	failure := cmp.Or(lockedFailure, fatalError, nativeFailure, pendingError)
	confirmedFailure := lockedFailure != nil || fatalError != nil || nativeFailure != nil || pendingErrorAtFinish || (sourceClosed && pendingError != nil)
	if completed && failure == nil && ctx.Err() == nil {
		switch {
		case sawWithheldToolCall:
			failure = errors.New("aisdk: model response contained a tool call even though tool choice was none")
		case !withholdToolParts && step.FinishReason.Unified != provider.FinishReasonInterrupted:
			failure = validateToolChoice(*cfg.toolChoice, step.ToolCalls)
		}
		if failure != nil {
			confirmedFailure = true
			step.FinishReason.Unified = provider.FinishReasonError
			r.recordStreamError(failure)
			r.reportStreamError(cfg, failure)
		}
	}
	if completed || partialCompleted || (terminated && ctx.Err() == nil) {
		if failure == nil && ctx.Err() == nil {
			if err := r.executeTools(ctx, &step, cfg, stepContext, currentMsgs); err != nil {
				return step, stepStreamOutcome{hasOutput: hasOutput}, err
			}
		}
		if r.transforms == nil {
			if len(step.toolOutcomes) > 1 {
				sortToolResultsByCall(step.ToolCalls, step.toolOutcomes, step.ToolResults)
			}
			step.Content = buildContent(step.StepResult, step.toolOutcomes)
			step.Response.Messages = ToResponseMessages(buildResponseContent(step.StepResult, step.toolOutcomes))
		}
		r.emit(StreamFinishStep{
			Response:         &responseMeta,
			Usage:            &step.Usage,
			FinishReason:     step.FinishReason,
			ProviderMetadata: step.ProviderMetadata,
		})
	}

	return step, stepStreamOutcome{
		completed: completed, terminated: terminated, hasOutput: hasOutput,
		confirmedFailure: confirmedFailure, failure: failure,
	}, nil
}

func (r *StreamTextResult) reportStreamError(cfg *streamConfig, err error) {
	part := StreamError{Error: err}
	r.emit(part)
	r.callOnChunk(cfg, part)
	if r.transforms == nil && cfg.onError != nil {
		cfg.onError(err)
	}
}

func validateToolChoice(choice provider.ToolChoice, calls []ToolCall) error {
	switch choice.Type {
	case provider.ToolChoiceRequired:
		if len(calls) == 0 {
			return errors.New("aisdk: tool choice required but model response did not contain a tool call")
		}
	case provider.ToolChoiceTool:
		seen := make(map[string]bool, len(calls))
		for i := len(calls) - 1; i >= 0; i-- {
			call := calls[i]
			if seen[call.ToolCallID] {
				continue
			}
			seen[call.ToolCallID] = true
			if call.ToolName == choice.ToolName {
				return nil
			}
		}
		return fmt.Errorf("aisdk: tool choice requires %q but model response did not contain a call to that tool", choice.ToolName)
	}
	return nil
}

func isSemanticOutputStreamPart(part provider.StreamPart) bool {
	switch part.Type {
	case provider.PartTextDelta, provider.PartReasoningDelta, provider.PartToolInputDelta:
		return part.Delta != ""
	case provider.PartFile, provider.PartReasoningFile, provider.PartToolCall:
		return true
	default:
		return false
	}
}

func (r *StreamTextResult) handleToolCall(
	part provider.StreamPart,
	step *stepDraft,
	cfg *streamConfig,
	toolTitleByID map[string]string,
	stepContext any,
) {
	t, toolExists := cfg.tools[part.ToolName]
	unavailable := !toolExists && !part.ProviderExecuted
	parsedInput := json.RawMessage(part.Input)
	if !unavailable && strings.TrimSpace(part.Input) == "" {
		parsedInput = json.RawMessage(`{}`)
	}
	validJSON := json.Valid(parsedInput)
	if !validJSON {
		parsedInput, _ = json.Marshal(part.Input)
	}

	if unavailable {
		availableTools := make([]string, 0, len(cfg.tools))
		for name := range cfg.tools {
			availableTools = append(availableTools, name)
		}
		sort.Strings(availableTools)
		// Prefix matches upstream `NoSuchToolError`'s default error message
		// format in @ai-sdk/provider. Keeping it byte-identical lets
		// conformance fixtures compare without per-provider patching.
		errMsg := fmt.Sprintf("AI_NoSuchToolError: Model tried to call unavailable tool '%s'. Available tools: %s.", part.ToolName, strings.Join(availableTools, ", "))
		if cfg.tools == nil {
			errMsg = fmt.Sprintf("AI_NoSuchToolError: Model tried to call unavailable tool '%s'. No tools are available.", part.ToolName)
		}
		r.rejectToolCall(part, parsedInput, step, cfg, toolTitleByID, errors.New(errMsg))
		return
	}

	if !validJSON {
		r.rejectToolCall(part, parsedInput, step, cfg, toolTitleByID, fmt.Errorf("invalid JSON input for tool %q", part.ToolName))
		return
	}
	if toolExists {
		if t.InputSchema.Compiled() != nil {
			if err := t.InputSchema.Validate(parsedInput); err != nil {
				r.rejectToolCall(part, parsedInput, step, cfg, toolTitleByID, fmt.Errorf("invalid input for tool %s: %w", part.ToolName, err))
				return
			}
		}
		if t.ValidateInput != nil {
			if valErr := t.ValidateInput(parsedInput); valErr != nil {
				r.rejectToolCall(part, parsedInput, step, cfg, toolTitleByID, fmt.Errorf("invalid input for tool %s: %w", part.ToolName, valErr))
				return
			}
		}
	}

	title := part.Title
	if title == "" {
		title = toolTitleByID[part.ToolCallID]
	}

	dynamic := isDynamic(part.ToolName, part.Dynamic, cfg.tools)

	tc := ToolCall{
		ToolCallID:       part.ToolCallID,
		ToolName:         part.ToolName,
		Input:            parsedInput,
		ProviderExecuted: part.ProviderExecuted,
		Dynamic:          dynamic,
		Title:            title,
		ProviderMetadata: part.ProviderMetadata,
	}
	step.ToolCalls = append(step.ToolCalls, tc)

	tsp := StreamToolCall{
		ToolCallID: part.ToolCallID, ToolName: part.ToolName,
		Input: parsedInput, ProviderExecuted: part.ProviderExecuted,
		Dynamic: dynamic, Title: title, ProviderMetadata: part.ProviderMetadata,
	}
	r.emit(tsp)
	r.callOnChunk(cfg, tsp)

	if toolExists && t.OnInputAvailable != nil {
		t.OnInputAvailable(parsedInput, ToolExecutionOptions{ToolCallID: part.ToolCallID, Context: stepContext})
	}
}

func (r *StreamTextResult) handleToolResult(
	part provider.StreamPart,
	step *stepDraft,
	cfg *streamConfig,
	providerResultTools ToolSet,
) error {
	preliminary := part.Preliminary != nil && *part.Preliminary
	dynamic := part.Dynamic
	var input json.RawMessage
	for _, toolCall := range step.ToolCalls {
		if toolCall.ToolCallID == part.ToolCallID {
			input = toolCall.Input
			break
		}
	}

	tr := ToolResult{
		ToolCallID:       part.ToolCallID,
		ToolName:         part.ToolName,
		Input:            input,
		Output:           part.Result,
		IsError:          part.IsError,
		ProviderExecuted: true,
		Dynamic:          dynamic,
		Preliminary:      preliminary,
		ProviderMetadata: part.ProviderMetadata,
	}
	if part.IsError {
		tr.Error = toolResultError(part.Result)
		if !preliminary {
			step.toolOutcomes = append(step.toolOutcomes, tr)
			if r.transforms != nil {
				r.transforms.projection.rememberHostedError(tr)
			}
		}
		tsp := StreamToolError{
			ToolCallID: part.ToolCallID, ToolName: part.ToolName,
			Input: input, Error: tr.Error, ProviderExecuted: true,
			Dynamic: dynamic, Preliminary: preliminary, ProviderMetadata: part.ProviderMetadata,
		}
		r.emit(tsp)
		r.callOnChunk(cfg, tsp)
		return nil
	}

	tsp := StreamToolResult{
		ToolCallID: part.ToolCallID, ToolName: part.ToolName,
		Input: input, Output: part.Result, ProviderExecuted: true,
		Dynamic: dynamic, Preliminary: preliminary, ProviderMetadata: part.ProviderMetadata,
	}
	r.emit(tsp)
	r.callOnChunk(cfg, tsp)
	if preliminary {
		return nil
	}

	if tool, ok := providerResultTools[part.ToolName]; r.transforms == nil && ok && tool.ToModelOutput != nil {
		modelOutput, err := tool.ToModelOutput(ToolOutputContext{
			ToolCallID: part.ToolCallID,
			Input:      input,
			Output:     part.Result,
		})
		if err != nil {
			return fmt.Errorf("converting provider-executed tool result: %w", err)
		}
		tr.ModelOutput = modelOutput
	}
	step.recordToolResult(tr)
	return nil
}

// sortToolResultsByCall puts both published results and complete tool outcomes
// in step.ToolCalls order. Outcomes are collected during model streaming
// (provider-executed and rejected calls), before execution (denied calls), and
// after execution (local tools). Upstream exposes arrival order; Go exposes
// call order, as recorded in test/conformance/upstream.yaml. Results with no
// call in this step sort first, and results for the same call keep their order.
func sortToolResultsByCall(calls []ToolCall, outcomes ...[]ToolResult) {
	position := make(map[string]int, len(calls))
	for i, tc := range calls {
		if _, seen := position[tc.ToolCallID]; !seen {
			position[tc.ToolCallID] = i
		}
	}
	rank := func(tr ToolResult) int {
		if i, ok := position[tr.ToolCallID]; ok {
			return i
		}
		return -1
	}
	byCall := func(a, b ToolResult) int { return cmp.Compare(rank(a), rank(b)) }
	for _, results := range outcomes {
		slices.SortStableFunc(results, byCall)
	}
}

// toolExecOutcome holds the result of a single tool execution, including
// the stream event to emit when that tool completes.
type toolExecOutcome struct {
	result ToolResult
	event  TextStreamPart // StreamToolResult or StreamToolError
}

// rejectToolCall records an invalid tool call and emits its call/error events.
func (r *StreamTextResult) rejectToolCall(
	part provider.StreamPart,
	input json.RawMessage,
	step *stepDraft,
	cfg *streamConfig,
	toolTitleByID map[string]string,
	err error,
) {
	title := part.Title
	if title == "" {
		title = toolTitleByID[part.ToolCallID]
	}
	dynamicTrue := true

	tc := ToolCall{
		ToolCallID:       part.ToolCallID,
		ToolName:         part.ToolName,
		Input:            input,
		Invalid:          true,
		Error:            err,
		ProviderExecuted: part.ProviderExecuted,
		Dynamic:          &dynamicTrue,
		Title:            title,
		ProviderMetadata: part.ProviderMetadata,
	}
	step.ToolCalls = append(step.ToolCalls, tc)
	toolCallPart := StreamToolCall{
		ToolCallID:       part.ToolCallID,
		ToolName:         part.ToolName,
		Input:            input,
		Invalid:          true,
		Error:            err,
		ProviderExecuted: part.ProviderExecuted,
		Dynamic:          &dynamicTrue,
		Title:            title,
		ProviderMetadata: part.ProviderMetadata,
	}
	r.emit(toolCallPart)
	r.callOnChunk(cfg, toolCallPart)
	if part.ProviderExecuted {
		return
	}

	step.toolOutcomes = append(step.toolOutcomes, ToolResult{
		ToolCallID: part.ToolCallID,
		ToolName:   part.ToolName,
		Input:      input,
		IsError:    true,
		Error:      err,
		Dynamic:    &dynamicTrue,
		Title:      title,
		ModelOutput: &provider.ToolResultOutput{
			Type: provider.ToolOutputErrorText,
			Text: err.Error(),
		},
	})

	toolErrorPart := StreamToolError{
		ToolCallID: part.ToolCallID,
		ToolName:   part.ToolName,
		Input:      input,
		Error:      err,
		Dynamic:    &dynamicTrue,
		Title:      title,
	}
	r.emit(toolErrorPart)
	r.callOnChunk(cfg, toolErrorPart)
}

// executeTools runs after PartFinish and processes every tool call recorded
// during the stream loop. Compared to upstream
// create-execute-tools-transformation.ts, which emits each
// tool-approval-request/response immediately after its tool-call chunk, Go
// batches all approval/execution work here so the stream-read loop stays free
// of tool I/O. This produces a different in-step ordering on the wire (all
// tool-call chunks first, then all approval/result chunks) which is locked by
// TestStreamTextToolApproval_MixedBlockedAndUnblockedTools. Adjacency is not
// part of the upstream UI protocol contract, so consumers that care only about
// chunk identity (the documented contract) remain compatible.
func (r *StreamTextResult) executeTools(
	ctx context.Context,
	step *stepDraft,
	cfg *streamConfig,
	stepContext any,
	currentMsgs []provider.Message,
) error {
	type executableTool struct {
		tc   ToolCall
		tool Tool
	}

	var executable []executableTool
	for _, tc := range step.ToolCalls {
		if r.transforms != nil && ctx.Err() != nil {
			return nil
		}
		if tc.Invalid {
			continue
		}
		tool, ok := cfg.tools[tc.ToolName]
		if !ok {
			continue
		}
		execOpts := ToolExecutionOptions{
			ToolCallID: tc.ToolCallID,
			Messages:   currentMsgs,
			Context:    stepContext,
		}
		decision, err := resolveToolApprovalDecision(cfg, tool, tc, execOpts)
		if err != nil {
			return err
		}
		switch decision.Status {
		case ToolApprovalNotApplicable:
			// execute normally below
		case ToolApprovalUserApproval:
			approvalID := generateConfigID(cfg)
			req := newToolApprovalRequest(approvalID, tc, false)
			req.Reason = decision.Reason
			if err := maybeSignToolApproval(cfg.toolApprovalSecret, &req); err != nil {
				return err
			}
			step.ToolApprovalRequests = append(step.ToolApprovalRequests, req)
			r.emitToolApprovalRequest(cfg, req)
			continue
		case ToolApprovalApproved:
			approvalID := generateConfigID(cfg)
			req := newToolApprovalRequest(approvalID, tc, true)
			if err := maybeSignToolApproval(cfg.toolApprovalSecret, &req); err != nil {
				return err
			}
			resp := newToolApprovalResponse(approvalID, tc, true, decision.Reason)
			step.ToolApprovalRequests = append(step.ToolApprovalRequests, req)
			step.ToolApprovalResponses = append(step.ToolApprovalResponses, resp)
			r.emitToolApprovalRequest(cfg, req)
			r.emitToolApprovalResponse(cfg, resp)
		case ToolApprovalDenied:
			approvalID := generateConfigID(cfg)
			req := newToolApprovalRequest(approvalID, tc, true)
			// Left unsigned, as upstream does: the signature does not bind the
			// decision, so a signed denial could be replayed as approved.
			resp := newToolApprovalResponse(approvalID, tc, false, decision.Reason)
			step.ToolApprovalRequests = append(step.ToolApprovalRequests, req)
			step.ToolApprovalResponses = append(step.ToolApprovalResponses, resp)
			// Keep the synthetic execution-denied outcome in history and
			// Content, not ToolResults. The Go stream emits only approval
			// request/response here, unlike the resume-from-history flow.
			if !tc.ProviderExecuted {
				step.toolOutcomes = append(step.toolOutcomes, ToolResult{ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: tc.Input, ModelOutput: &provider.ToolResultOutput{Type: provider.ToolOutputExecutionDenied, Reason: denialReason(decision.Reason)}, Dynamic: tc.Dynamic, Title: tc.Title, ProviderMetadata: tc.ProviderMetadata})
			}
			r.emitToolApprovalRequest(cfg, req)
			r.emitToolApprovalResponse(cfg, resp)
			continue
		default:
			return fmt.Errorf("aisdk: unsupported tool approval status %q", decision.Status)
		}
		if tc.ProviderExecuted || !isExecutableTool(tool) {
			continue
		}
		executable = append(executable, executableTool{tc: tc, tool: tool})
	}

	executionAllowed := step.FinishReason.Unified == provider.FinishReasonStop || step.FinishReason.Unified == provider.FinishReasonToolCalls
	if len(executable) == 0 || !executionAllowed || (r.transforms != nil && ctx.Err() != nil) {
		return nil
	}

	outcomes := make([]toolExecOutcome, len(executable))
	r.runToolsEmitOnCompletion(ctx, cfg, outcomes, func(i int, emit func(context.Context, TextStreamPart) error) {
		et := executable[i]
		r.executeSingleTool(ctx, step.StepNumber, step.Model, cfg, et.tc, et.tool, stepContext, currentMsgs, outcomes, i, emit)
	})

	// Events went out as each tool completed; results stay in call order.
	for _, out := range outcomes {
		switch out.event.(type) {
		case nil:
			continue
		case StreamToolResult:
			step.recordToolResult(out.result)
		default:
			step.toolOutcomes = append(step.toolOutcomes, out.result)
		}
	}
	return nil
}

// runToolsEmitOnCompletion serializes tool events and OnChunk calls while
// tools execute concurrently.
func (r *StreamTextResult) runToolsEmitOnCompletion(ctx context.Context, cfg *streamConfig, outcomes []toolExecOutcome, exec func(int, func(context.Context, TextStreamPart) error)) {
	workers := len(outcomes)
	if cfg.toolCallConcurrency != nil {
		workers = min(workers, *cfg.toolCallConcurrency)
	}
	if workers == 0 {
		return
	}

	events := make(chan TextStreamPart, len(outcomes))
	emitPreliminary := func(ctx context.Context, part TextStreamPart) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case events <- part:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var next atomic.Uint64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(outcomes) || ctx.Err() != nil {
					return
				}
				exec(i, emitPreliminary)
				if event := outcomes[i].event; event != nil {
					events <- event
				}
			}
		})
	}
	go func() {
		wg.Wait()
		close(events)
	}()
	for event := range events {
		r.emit(event)
		r.callOnChunk(cfg, event)
	}
}

func newToolApprovalRequest(approvalID string, tc ToolCall, isAutomatic bool) ToolApprovalRequest {
	return ToolApprovalRequest{
		ApprovalID:       approvalID,
		ToolCallID:       tc.ToolCallID,
		ToolName:         tc.ToolName,
		Input:            tc.Input,
		ProviderExecuted: tc.ProviderExecuted,
		Dynamic:          tc.Dynamic,
		Title:            tc.Title,
		IsAutomatic:      isAutomatic,
		ProviderMetadata: tc.ProviderMetadata,
	}
}

func newToolApprovalResponse(approvalID string, tc ToolCall, approved bool, reason string) ToolApprovalResponse {
	return ToolApprovalResponse{
		ApprovalID:       approvalID,
		ToolCallID:       tc.ToolCallID,
		ToolName:         tc.ToolName,
		Approved:         approved,
		Reason:           reason,
		ProviderExecuted: tc.ProviderExecuted,
		Dynamic:          tc.Dynamic,
		Title:            tc.Title,
		ProviderMetadata: tc.ProviderMetadata,
	}
}

func (r *StreamTextResult) emitToolApprovalRequest(cfg *streamConfig, req ToolApprovalRequest) {
	tsp := StreamToolApprovalRequest(req)
	r.emit(tsp)
	r.callOnChunk(cfg, tsp)
}

func (r *StreamTextResult) emitToolApprovalResponse(cfg *streamConfig, resp ToolApprovalResponse) {
	tsp := StreamToolApprovalResponse(resp)
	r.emit(tsp)
	r.callOnChunk(cfg, tsp)
}

func runLocalTool(ctx context.Context, timeout TimeoutConfig, tc ToolCall, tool Tool, opts ToolExecutionOptions, emit func(context.Context, TextStreamPart) error) (json.RawMessage, error) {
	budget, overridden := timeout.Tools[tc.ToolName]
	if !overridden {
		budget = timeout.Tool
	}
	if overridden || budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	if tool.ExecuteStream == nil {
		return tool.Execute(ctx, tc.Input, opts)
	}

	var output json.RawMessage
	err := tool.ExecuteStream(ctx, tc.Input, opts, func(value json.RawMessage) error {
		preliminary := append(json.RawMessage(nil), value...)
		if err := emit(ctx, StreamToolResult{
			ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: tc.Input,
			Output: preliminary, Preliminary: true, Dynamic: tc.Dynamic,
			Title: tc.Title, ProviderMetadata: tc.ProviderMetadata,
		}); err != nil {
			return err
		}
		output = preliminary
		return nil
	})
	if err == nil {
		err = ctx.Err()
	}
	return output, err
}

func (r *StreamTextResult) executeSingleTool(
	ctx context.Context,
	stepNumber int,
	model StepModel,
	cfg *streamConfig,
	tc ToolCall,
	tool Tool,
	stepContext any,
	currentMsgs []provider.Message,
	outcomes []toolExecOutcome,
	index int,
	emit func(context.Context, TextStreamPart) error,
) {
	if len(cfg.transforms) > 0 && ctx.Err() != nil {
		return
	}
	if cfg.onToolCallStart != nil {
		cfg.onToolCallStart(OnToolCallStartState{
			StepNumber: stepNumber,
			Model:      model,
			ToolCall:   tc,
		})
	}

	if len(cfg.transforms) > 0 && ctx.Err() != nil {
		return
	}
	start := time.Now()
	opts := ToolExecutionOptions{ToolCallID: tc.ToolCallID, Messages: slices.Clone(currentMsgs), Context: stepContext}
	output, err := runLocalTool(ctx, cfg.timeout, tc, tool, opts, emit)
	durationMs := time.Since(start).Milliseconds()

	if err != nil {
		outcomes[index] = toolExecOutcome{
			result: ToolResult{
				ToolCallID:       tc.ToolCallID,
				ToolName:         tc.ToolName,
				Input:            tc.Input,
				IsError:          true,
				Error:            err,
				ProviderMetadata: tc.ProviderMetadata,
				Dynamic:          tc.Dynamic,
				Title:            tc.Title,
				ModelOutput: &provider.ToolResultOutput{
					Type: provider.ToolOutputErrorText,
					Text: err.Error(),
				},
			},
			event: StreamToolError{
				ToolCallID: tc.ToolCallID, ToolName: tc.ToolName,
				Input: tc.Input, Error: err, Dynamic: tc.Dynamic,
				Title: tc.Title, ProviderMetadata: tc.ProviderMetadata,
			},
		}

		if cfg.onToolCallFinish != nil {
			cfg.onToolCallFinish(OnToolCallFinishState{
				StepNumber: stepNumber,
				Model:      model,
				ToolCall:   tc,
				DurationMs: durationMs,
				Success:    false,
				Error:      err,
			})
		}
		return
	}

	var modelOutput *provider.ToolResultOutput
	if tool.ToModelOutput != nil && (len(cfg.transforms) == 0 || stepNumber == approvalResumeStepNumber) {
		mo, moErr := tool.ToModelOutput(ToolOutputContext{
			ToolCallID: tc.ToolCallID,
			Input:      tc.Input,
			Output:     output,
		})
		if moErr != nil {
			outcomes[index] = toolExecOutcome{
				result: ToolResult{
					ToolCallID:       tc.ToolCallID,
					ToolName:         tc.ToolName,
					Input:            tc.Input,
					IsError:          true,
					Error:            moErr,
					ProviderMetadata: tc.ProviderMetadata,
					Dynamic:          tc.Dynamic,
					Title:            tc.Title,
					ModelOutput: &provider.ToolResultOutput{
						Type: provider.ToolOutputErrorText,
						Text: moErr.Error(),
					},
				},
				event: StreamToolError{
					ToolCallID: tc.ToolCallID, ToolName: tc.ToolName,
					Input: tc.Input, Error: moErr, Dynamic: tc.Dynamic,
					Title: tc.Title, ProviderMetadata: tc.ProviderMetadata,
				},
			}

			if cfg.onToolCallFinish != nil {
				cfg.onToolCallFinish(OnToolCallFinishState{
					StepNumber: stepNumber,
					Model:      model,
					ToolCall:   tc,
					DurationMs: durationMs,
					Success:    false,
					Error:      moErr,
				})
			}
			return
		}
		modelOutput = mo
	}

	outcomes[index] = toolExecOutcome{
		result: ToolResult{
			ToolCallID:       tc.ToolCallID,
			ToolName:         tc.ToolName,
			Input:            tc.Input,
			Output:           output,
			ModelOutput:      modelOutput,
			ProviderMetadata: tc.ProviderMetadata,
			Dynamic:          tc.Dynamic,
			Title:            tc.Title,
		},
		event: StreamToolResult{
			ToolCallID: tc.ToolCallID, ToolName: tc.ToolName,
			Input: tc.Input, Output: output, Dynamic: tc.Dynamic,
			Title: tc.Title, ProviderMetadata: tc.ProviderMetadata,
		},
	}

	if cfg.onToolCallFinish != nil {
		cfg.onToolCallFinish(OnToolCallFinishState{
			StepNumber: stepNumber,
			Model:      model,
			ToolCall:   tc,
			DurationMs: durationMs,
			Success:    true,
			Output:     output,
		})
	}
}

func (r *StreamTextResult) emit(part TextStreamPart) {
	if r.transforms != nil {
		r.transforms.emit(part)
		return
	}
	r.publish(part)
}

// publish sends one part to FullStream. A consumer that stops reading leaves
// the buffer full, which parked the run goroutine for good: Wait and every
// blocking accessor then waited on a goroutine that could no longer finish.
// Once the run's context is cancelled, by the caller or by a configured
// timeout, the part is dropped instead, which is the escape hatch the streaming
// guide documents.
//
// The non-blocking attempt comes first so a part that still fits is always
// delivered. Without it, select would pick at random between a ready send and a
// cancelled context, and a live consumer could lose the abort part that ends
// the stream.
func (r *StreamTextResult) publish(part TextStreamPart) {
	select {
	case r.fullStream <- part:
		return
	default:
	}
	select {
	case r.fullStream <- part:
	case <-r.ctxDone:
	}
}

func (r *StreamTextResult) abort(ctx context.Context, cfg *streamConfig, startupErr error) {
	if p := r.transforms; p != nil {
		if p.ctx.Err() == nil {
			return
		}
		ctx = p.ctx
		r.transforms = nil
	}
	r.totalUsage = aggregateUsage(r.steps)
	if cfg.onAbort != nil {
		cfg.onAbort(OnAbortState{Steps: r.steps})
	}
	part := StreamAbort{}
	cause := context.Cause(ctx)
	if cause != nil {
		part.Reason = cause.Error()
	}
	if startupErr == nil {
		startupErr = cause
	}
	r.mu.Lock()
	r.abortErr = startupErr
	r.mu.Unlock()
	r.emit(part)
	r.callOnChunk(cfg, part)
}

func (r *StreamTextResult) emitPartialOutput(out Output, text string) bool {
	v, ok := out.ParsePartial(text)
	if !ok {
		return false
	}
	if elements, isSlice := v.([]json.RawMessage); isSlice {
		var overflow error
		if bounded, ok := out.(BoundedArrayOutput); ok {
			if limit, ok := bounded.MaxItems(); ok {
				limit = max(limit, 0)
				if len(elements) > limit {
					elements = elements[:limit]
					overflow = fmt.Errorf("%w: elements array must contain at most %d items", ErrInvalidOutputText, limit)
				}
			}
		}
		for i := r.emittedElementCount; i < len(elements); i++ {
			r.elementStream.send(elements[i])
		}
		r.emittedElementCount = max(r.emittedElementCount, len(elements))
		if overflow != nil {
			r.mu.Lock()
			if r.elementStreamErr == nil {
				r.elementStreamErr = overflow
			}
			r.mu.Unlock()
			r.elementStream.close()
		}
	}

	var data json.RawMessage
	if raw, isRaw := v.(json.RawMessage); isRaw {
		data = raw
	} else {
		var err error
		data, err = json.Marshal(v)
		if err != nil {
			return false
		}
	}
	canonical, err := canonicalPartialJSON(data)
	if err != nil || canonical == r.lastPartialJSON {
		return false
	}
	r.lastPartialJSON = canonical
	r.partialOutputStream.send(data)
	return true
}

func canonicalPartialJSON(data json.RawMessage) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return "", errors.New("aisdk: trailing data after partial JSON value")
	}
	canonical, err := json.Marshal(value)
	return string(canonical), err
}

func (r *StreamTextResult) emitInvocationError(err error, onError func(error)) {
	if r.transforms == nil {
		r.emitError(err, onError)
		return
	}
	r.recordStreamError(err)
	r.emit(StreamError{Error: err})
}

func (r *StreamTextResult) emitError(err error, onError func(error)) {
	r.emitStreamError(err, onError)
	if r.transforms == nil {
		r.emit(StreamFinish{})
	}
}

func (r *StreamTextResult) emitStreamError(err error, onError func(error)) {
	if r.transforms != nil {
		r.transforms.emitTerminalError(err)
		return
	}
	r.recordStreamError(err)
	r.emit(StreamError{Error: err})
	if onError != nil {
		onError(err)
	}
}

func (r *StreamTextResult) recordStreamError(err error) {
	r.mu.Lock()
	if r.firstError == nil {
		r.firstError = err
	}
	r.mu.Unlock()
}

type collectedToolApproval struct {
	request               provider.ContentPart
	response              provider.ContentPart
	toolCall              provider.ContentPart
	toolCallOrder         int
	hasExistingToolResult bool
}

const approvalResumeStepNumber = -1

func (r *StreamTextResult) resolveToolApprovals(ctx context.Context, cfg *streamConfig, msgs []provider.Message) ([]provider.Message, error) {
	approved, denied, err := collectToolApprovals(msgs)
	if err != nil {
		return nil, err
	}
	if len(approved) == 0 && len(denied) == 0 {
		return msgs, nil
	}

	// cloneMessages is shallow: only the slice header is copied. This is safe
	// because resolveToolApprovals only appends a new tool message and never
	// mutates existing message Content slices.
	resultMsgs := cloneMessages(msgs)

	localApproved := slices.DeleteFunc(slices.Clone(approved), isProviderExecutedApproval)
	approved, demoted, err := validateApprovedToolApprovals(cfg, msgs, localApproved)
	if err != nil {
		return nil, err
	}
	localDenied := append(slices.DeleteFunc(slices.Clone(denied), isProviderExecutedApproval), demoted...)
	providerDenied := slices.DeleteFunc(slices.Clone(denied), func(approval collectedToolApproval) bool {
		return !isProviderExecutedApproval(approval)
	})
	denied = append(denied, demoted...)
	for _, approval := range slices.Concat(localDenied, providerDenied) {
		deniedEvent := StreamToolOutputDenied{ToolCallID: approval.toolCall.ToolCallID, ToolName: approval.toolCall.ToolName}
		r.emit(deniedEvent)
		r.callOnChunk(cfg, deniedEvent)
	}
	if r.transforms != nil && ctx.Err() != nil {
		return msgs, nil
	}

	type executableApproval struct {
		tc    ToolCall
		tool  Tool
		order int
	}
	var executable []executableApproval
	for _, approval := range approved {
		tool, ok := cfg.tools[approval.toolCall.ToolName]
		if !ok || !isExecutableTool(tool) {
			return nil, &ToolNotExecutableError{ToolName: approval.toolCall.ToolName}
		}
		tc := ToolCall{
			ToolCallID:       approval.toolCall.ToolCallID,
			ToolName:         approval.toolCall.ToolName,
			Input:            approval.toolCall.Input,
			ProviderExecuted: approval.toolCall.ProviderExecuted,
		}
		executable = append(executable, executableApproval{tc: tc, tool: tool, order: approval.toolCallOrder})
	}
	slices.SortStableFunc(executable, func(a, b executableApproval) int {
		return cmp.Compare(a.order, b.order)
	})

	outcomes := make([]toolExecOutcome, len(executable))
	r.runToolsEmitOnCompletion(ctx, cfg, outcomes, func(i int, emit func(context.Context, TextStreamPart) error) {
		et := executable[i]
		r.executeSingleTool(ctx, approvalResumeStepNumber, StepModel{}, cfg, et.tc, et.tool, cfg.runtimeContext, msgs, outcomes, i, emit)
	})

	approvedToolParts := make([]provider.ContentPart, 0, len(executable))
	for _, out := range outcomes {
		if out.event == nil {
			continue
		}
		approvedToolParts = append(approvedToolParts, provider.ContentPart{
			Type:       provider.ContentPartTypeToolResult,
			ToolCallID: out.result.ToolCallID,
			ToolName:   out.result.ToolName,
			Output:     toolResultOutput(out.result),
		})
	}

	deniedToolParts := make([]provider.ContentPart, 0, len(denied))
	for _, approval := range denied {
		if approval.hasExistingToolResult || (approval.toolCall.ProviderExecuted && !cfg.providerExecutedDenialResults) {
			continue
		}
		output := &provider.ToolResultOutput{
			Type:   provider.ToolOutputExecutionDenied,
			Reason: denialReason(approval.response.Reason),
		}
		if approval.toolCall.ProviderExecuted {
			output.ProviderOptions = providerExecutedDenialOptions(approval.response.ApprovalID)
		}
		deniedToolParts = append(deniedToolParts, provider.ContentPart{
			Type:       provider.ContentPartTypeToolResult,
			ToolCallID: approval.toolCall.ToolCallID,
			ToolName:   approval.toolCall.ToolName,
			Output:     output,
		})
	}

	// Approved tool results go before synthetic execution-denied results so
	// the next-step prompt order matches upstream stream-text.ts.
	toolParts := append(approvedToolParts, deniedToolParts...)
	if len(toolParts) > 0 {
		resultMsgs = append(resultMsgs, provider.NewToolMessage(toolParts...))
	}
	return resultMsgs, nil
}

func isProviderExecutedApproval(approval collectedToolApproval) bool {
	return approval.toolCall.ProviderExecuted
}

func providerExecutedDenialOptions(approvalID string) provider.ProviderOptions {
	raw, _ := json.Marshal(struct {
		ApprovalID string `json:"approvalId"`
	}{ApprovalID: approvalID})
	return provider.ProviderOptions{
		deniedApprovalCorrelationProvider: provider.RawProviderOption{Key: deniedApprovalCorrelationProvider, Raw: raw},
	}
}

func validateApprovedToolApprovals(cfg *streamConfig, msgs []provider.Message, approvals []collectedToolApproval) ([]collectedToolApproval, []collectedToolApproval, error) {
	approved := make([]collectedToolApproval, 0, len(approvals))
	var denied []collectedToolApproval

	for _, approval := range approvals {
		if err := validateToolApprovalSignature(cfg.toolApprovalSecret, approval); err != nil {
			return nil, nil, err
		}

		tool, ok := cfg.tools[approval.toolCall.ToolName]
		if ok && isExecutableTool(tool) {
			if tool.InputSchema.Compiled() != nil && isJSONObject(approval.toolCall.Input) {
				if err := tool.InputSchema.Validate(approval.toolCall.Input); err != nil {
					return nil, nil, fmt.Errorf("invalid input for tool %s: %w", approval.toolCall.ToolName, err)
				}
			}
			if tool.ValidateInput != nil {
				if err := tool.ValidateInput(approval.toolCall.Input); err != nil {
					return nil, nil, fmt.Errorf("invalid input for tool %s: %w", approval.toolCall.ToolName, err)
				}
			}
		}

		if ok {
			decision, err := resolveToolApprovalDecision(cfg, tool, ToolCall{
				ToolCallID:       approval.toolCall.ToolCallID,
				ToolName:         approval.toolCall.ToolName,
				Input:            approval.toolCall.Input,
				ProviderExecuted: approval.toolCall.ProviderExecuted,
				ProviderMetadata: optionsToProviderMetadata(approval.toolCall.ProviderOptions),
			}, ToolExecutionOptions{
				ToolCallID: approval.toolCall.ToolCallID,
				Messages:   msgs,
				Context:    cfg.runtimeContext,
			})
			if err != nil {
				return nil, nil, err
			}
			if decision.Status == ToolApprovalDenied {
				approvedFalse := false
				approval.response.Approved = &approvedFalse
				if decision.Reason != "" {
					approval.response.Reason = decision.Reason
				}
				denied = append(denied, approval)
				continue
			}
		}

		approved = append(approved, approval)
	}

	return approved, denied, nil
}

func validateToolApprovalSignature(secret []byte, approval collectedToolApproval) error {
	if len(secret) == 0 {
		return nil
	}
	if approval.request.Signature == "" {
		return &InvalidToolApprovalSignatureError{
			ApprovalID: approval.request.ApprovalID,
			ToolCallID: approval.toolCall.ToolCallID,
			Reason:     "missing signature",
		}
	}
	valid, err := verifyToolApprovalSignature(secret, approval.request.Signature, approval.request.ApprovalID, approval.toolCall.ToolCallID, approval.toolCall.ToolName, approval.toolCall.Input)
	if err != nil {
		return err
	}
	if !valid {
		return &InvalidToolApprovalSignatureError{
			ApprovalID: approval.request.ApprovalID,
			ToolCallID: approval.toolCall.ToolCallID,
			Reason:     "invalid signature",
		}
	}
	return nil
}

func collectToolApprovals(msgs []provider.Message) ([]collectedToolApproval, []collectedToolApproval, error) {
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != provider.RoleTool {
		return nil, nil, nil
	}
	last := msgs[len(msgs)-1]
	type orderedToolCall struct {
		part  provider.ContentPart
		order int
	}
	toolCallsByID := make(map[string]orderedToolCall)
	requestsByApprovalID := make(map[string]provider.ContentPart)
	nextToolCallIndex := 0
	for _, msg := range msgs {
		if msg.Role != provider.RoleAssistant {
			continue
		}
		for _, part := range msg.Content {
			switch part.Type {
			case provider.ContentPartTypeToolCall:
				toolCallsByID[part.ToolCallID] = orderedToolCall{part: part, order: nextToolCallIndex}
				nextToolCallIndex++
			case provider.ContentPartTypeToolApprovalRequest:
				requestsByApprovalID[part.ApprovalID] = part
			}
		}
	}

	// Dedup only against the last tool message, matching upstream
	// collect-tool-approvals.ts. If a caller resends an approval response after
	// a tool-result has been written into an earlier tool message but not the
	// most recent one, the tool will execute again. This is intentional: the
	// last tool message is the one being acted upon.
	existingResults := make(map[string]provider.ContentPart)
	for _, part := range last.Content {
		if part.Type == provider.ContentPartTypeToolResult {
			existingResults[part.ToolCallID] = part
		}
	}

	var approved []collectedToolApproval
	var denied []collectedToolApproval
	for _, response := range last.Content {
		if response.Type != provider.ContentPartTypeToolApprovalResponse {
			continue
		}
		if response.Approved == nil {
			return nil, nil, &InvalidToolApprovalError{ApprovalID: response.ApprovalID, Reason: "approved is required"}
		}
		request, ok := requestsByApprovalID[response.ApprovalID]
		if !ok {
			return nil, nil, &InvalidToolApprovalError{ApprovalID: response.ApprovalID}
		}
		existingResult, hasExistingResult := existingResults[request.ToolCallID]
		if hasExistingResult && (*response.Approved || existingResult.Output == nil || existingResult.Output.Type != provider.ToolOutputExecutionDenied) {
			continue
		}
		toolCall, ok := toolCallsByID[request.ToolCallID]
		if !ok {
			return nil, nil, &ToolCallNotFoundForApprovalError{
				ToolCallID: request.ToolCallID,
				ApprovalID: request.ApprovalID,
			}
		}
		approval := collectedToolApproval{
			request:               request,
			response:              response,
			toolCall:              toolCall.part,
			toolCallOrder:         toolCall.order,
			hasExistingToolResult: hasExistingResult,
		}
		if *response.Approved {
			approved = append(approved, approval)
		} else {
			denied = append(denied, approval)
		}
	}
	return approved, denied, nil
}

func cloneMessages(msgs []provider.Message) []provider.Message {
	result := make([]provider.Message, len(msgs))
	copy(result, msgs)
	return result
}

const systemMessagesNotAllowed = "System messages are not allowed in the prompt or messages fields. Use the instructions option instead."

func (cfg *baseConfig) preflightConversationRoles() error {
	if cfg.modelMessages != nil {
		return cfg.validateConversationMessages(cfg.modelMessages)
	}
	if cfg.allowSystemInMessages != nil && *cfg.allowSystemInMessages {
		return nil
	}
	for _, msg := range cfg.messages {
		if msg.Role == RoleSystem {
			text, opts := extractSystemContent(msg.Parts)
			if text != "" || len(opts) > 0 {
				return fmt.Errorf("aisdk: invalid prompt: %s", systemMessagesNotAllowed)
			}
		}
	}
	return nil
}

func (cfg *baseConfig) validateConversationMessages(msgs []provider.Message) error {
	if cfg.allowSystemInMessages != nil && *cfg.allowSystemInMessages {
		return nil
	}
	for _, msg := range msgs {
		if msg.Role == provider.RoleSystem {
			return fmt.Errorf("aisdk: invalid prompt: %s", systemMessagesNotAllowed)
		}
	}
	return nil
}

func sanitizePromptForProvider(msgs []provider.Message) ([]provider.Message, error) {
	approvalToolCallIDs := make(map[string]string)
	for _, msg := range msgs {
		if msg.Role != provider.RoleAssistant {
			continue
		}
		for _, part := range msg.Content {
			if part.Type == provider.ContentPartTypeToolApprovalRequest {
				approvalToolCallIDs[part.ApprovalID] = part.ToolCallID
			}
		}
	}

	approvedToolCallIDs := make(map[string]struct{})
	for _, msg := range msgs {
		if msg.Role != provider.RoleTool {
			continue
		}
		for _, part := range msg.Content {
			if part.Type != provider.ContentPartTypeToolApprovalResponse {
				continue
			}
			if toolCallID := approvalToolCallIDs[part.ApprovalID]; toolCallID != "" {
				approvedToolCallIDs[toolCallID] = struct{}{}
			}
		}
	}

	result := make([]provider.Message, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Role != provider.RoleAssistant && msg.Role != provider.RoleTool {
			result = append(result, msg)
			continue
		}
		filtered := msg
		filtered.Content = make([]provider.ContentPart, 0, len(msg.Content))
		for _, part := range msg.Content {
			if msg.Role == provider.RoleAssistant && part.Type == provider.ContentPartTypeToolApprovalRequest {
				continue
			}
			if msg.Role == provider.RoleTool && part.Type == provider.ContentPartTypeToolApprovalResponse && !part.ProviderExecuted {
				continue
			}
			if part.Type == provider.ContentPartTypeToolApprovalResponse {
				part = provider.ContentPart{Type: part.Type, ApprovalID: part.ApprovalID, Approved: part.Approved, Reason: part.Reason, ProviderOptions: part.ProviderOptions}
			}
			filtered.Content = append(filtered.Content, part)
		}
		if msg.Role == provider.RoleTool && len(result) > 0 && result[len(result)-1].Role == provider.RoleTool {
			previous := &result[len(result)-1]
			if len(previous.Content) > 0 && previous.ProviderOptions != nil {
				last := &previous.Content[len(previous.Content)-1]
				merged, err := provideroptions.MergeRaw(previous.ProviderOptions, last.ProviderOptions)
				if err != nil {
					return nil, fmt.Errorf("aisdk: merging tool message provider options: %w", err)
				}
				last.ProviderOptions = merged
			}
			previous.Content = append(previous.Content, filtered.Content...)
			previous.ProviderOptions = filtered.ProviderOptions
		} else {
			result = append(result, filtered)
		}
	}

	unresolved := make(map[string]struct{})
	unresolvedOrder := make([]string, 0)
	addUnresolved := func(toolCallID string) {
		if _, ok := unresolved[toolCallID]; ok {
			return
		}
		unresolved[toolCallID] = struct{}{}
		unresolvedOrder = append(unresolvedOrder, toolCallID)
	}
	removeUnresolved := func(toolCallID string) {
		if _, ok := unresolved[toolCallID]; !ok {
			return
		}
		delete(unresolved, toolCallID)
		for i, unresolvedToolCallID := range unresolvedOrder {
			if unresolvedToolCallID == toolCallID {
				unresolvedOrder = append(unresolvedOrder[:i], unresolvedOrder[i+1:]...)
				return
			}
		}
	}
	removeApproved := func() {
		for toolCallID := range approvedToolCallIDs {
			removeUnresolved(toolCallID)
		}
	}
	missingResultsError := func() error {
		if len(unresolvedOrder) == 0 {
			return nil
		}
		return &MissingToolResultsError{ToolCallIDs: append([]string(nil), unresolvedOrder...)}
	}

	for _, msg := range result {
		switch msg.Role {
		case provider.RoleAssistant:
			for _, part := range msg.Content {
				if part.Type == provider.ContentPartTypeToolCall && !part.ProviderExecuted {
					addUnresolved(part.ToolCallID)
				}
			}
		case provider.RoleTool:
			for _, part := range msg.Content {
				if part.Type == provider.ContentPartTypeToolResult {
					removeUnresolved(part.ToolCallID)
				}
			}
		case provider.RoleUser, provider.RoleSystem:
			removeApproved()
			if err := missingResultsError(); err != nil {
				return nil, err
			}
		}
	}

	removeApproved()
	if err := missingResultsError(); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(result, func(message provider.Message) bool {
		return message.Role == provider.RoleTool && len(message.Content) == 0
	}), nil
}

func (r *StreamTextResult) callOnChunk(cfg *streamConfig, tsp TextStreamPart) {
	if cfg.onChunk != nil && r.transforms == nil {
		cfg.onChunk(OnChunkState{Chunk: tsp})
	}
}

// Wait blocks until the stream completes.
func (r *StreamTextResult) Wait() {
	<-r.done
}

// Text returns the generated text from the last step.
// Blocks until the stream completes.
func (r *StreamTextResult) Text() string {
	r.Wait()
	if r.lastStep != nil {
		return r.lastStep.Text
	}
	return ""
}

// Reasoning returns the reasoning output from the last step.
// Blocks until the stream completes.
func (r *StreamTextResult) Reasoning() []ReasoningOutput {
	r.Wait()
	if r.lastStep != nil {
		return r.lastStep.Reasoning
	}
	return nil
}

// ToolCalls returns the tool calls from all recorded steps in step order.
// The returned slice is newly allocated. Blocks until the stream completes.
func (r *StreamTextResult) ToolCalls() []ToolCall {
	r.Wait()
	return r.toolCalls()
}

// ToolResults concatenates each recorded step's [StepResult.ToolResults] in step order.
// The returned slice is newly allocated. Blocks until the stream completes.
func (r *StreamTextResult) ToolResults() []ToolResult {
	r.Wait()
	return r.toolResults()
}

// Files returns the generated files from all recorded steps in step order.
// The returned slice is newly allocated. Blocks until the stream completes.
func (r *StreamTextResult) Files() []GeneratedFile {
	r.Wait()
	return r.files()
}

// Sources returns the sources from all recorded steps in step order.
// The returned slice is newly allocated. Blocks until the stream completes.
func (r *StreamTextResult) Sources() []Source {
	r.Wait()
	return r.sources()
}

// FinishReason returns the final stream finish reason when using transforms,
// or the last step's finish reason otherwise. Blocks until the stream completes.
func (r *StreamTextResult) FinishReason() provider.FinishReason {
	r.Wait()
	if r.transformedFinish != nil {
		return r.transformedFinish.FinishReason
	}
	if r.lastStep != nil {
		return r.lastStep.FinishReason
	}
	return provider.FinishReason{}
}

// Usage returns the final stream's total token usage. Blocks until the stream completes.
func (r *StreamTextResult) Usage() provider.Usage {
	return r.TotalUsage()
}

// TotalUsage returns the token usage reported by the transformed final finish,
// or the aggregate across recorded steps when no transform is configured.
// Blocks until the stream completes.
func (r *StreamTextResult) TotalUsage() provider.Usage {
	r.Wait()
	return r.totalUsage
}

// AggregateUsage is an alias for TotalUsage. Blocks until the stream completes.
func (r *StreamTextResult) AggregateUsage() provider.Usage {
	return r.TotalUsage()
}

// Steps returns all step results.
// Blocks until the stream completes.
func (r *StreamTextResult) Steps() []StepResult {
	r.Wait()
	return r.steps
}

// Warnings returns all warnings accumulated across steps.
// Blocks until the stream completes.
func (r *StreamTextResult) Warnings() []provider.Warning {
	r.Wait()
	return r.allWarnings
}

// Content returns the structured content from all recorded steps in step
// order. The returned slice is newly allocated. Blocks until the stream
// completes.
func (r *StreamTextResult) Content() []ContentPart {
	r.Wait()
	return r.content()
}

// ResponseMessages returns the full generated message history: tool messages
// produced by resolving approval responses before the first model call,
// followed by every recorded step's Response.Messages in step order. Unlike
// Response().Messages, which holds only the last step's messages, the result
// can be appended to the input messages to continue the conversation. The
// returned slice is newly allocated. Blocks until the stream completes.
func (r *StreamTextResult) ResponseMessages() []provider.Message {
	r.Wait()
	return r.responseMessages()
}

func (r *StreamTextResult) content() []ContentPart {
	return flattenSteps(r.steps, func(step StepResult) []ContentPart { return step.Content })
}

func (r *StreamTextResult) toolCalls() []ToolCall {
	return flattenSteps(r.steps, func(step StepResult) []ToolCall { return step.ToolCalls })
}

func (r *StreamTextResult) toolResults() []ToolResult {
	return flattenSteps(r.steps, func(step StepResult) []ToolResult { return step.ToolResults })
}

func (r *StreamTextResult) files() []GeneratedFile {
	return flattenSteps(r.steps, func(step StepResult) []GeneratedFile { return step.Files })
}

func (r *StreamTextResult) sources() []Source {
	return flattenSteps(r.steps, func(step StepResult) []Source { return step.Sources })
}

func (r *StreamTextResult) responseMessages() []provider.Message {
	return collectResponseMessages(r.initialResponseMessages, r.steps)
}

func (r *StreamTextResult) finishState() OnFinishState {
	projected := r.steps[len(r.steps)-1]
	projected.Content = r.content()
	projected.ToolCalls = r.toolCalls()
	projected.ToolResults = r.toolResults()
	projected.Files = r.files()
	projected.Sources = r.sources()
	projected.Warnings = slices.Clone(r.allWarnings)
	projected.Usage = r.totalUsage
	return OnFinishState{
		StepResult:       projected,
		Steps:            r.steps,
		TotalUsage:       r.totalUsage,
		ResponseMessages: r.responseMessages(),
	}
}

// Response returns the response metadata from the last step.
// Blocks until the stream completes.
func (r *StreamTextResult) Response() ResponseMetadata {
	r.Wait()
	return r.lastResponse
}

// ProviderMetadata returns the provider metadata from the last step.
// Blocks until the stream completes.
func (r *StreamTextResult) ProviderMetadata() provider.ProviderMetadata {
	r.Wait()
	return r.provMeta
}

// OutputValue returns the parsed structured output value, or nil if no Output
// was specified or parsing failed. Blocks until the stream completes.
func (r *StreamTextResult) OutputValue() any {
	r.Wait()
	return r.outputValue
}

// OutputError returns the structured output validation error, or nil
// if validation succeeded or no Output was specified.
// Blocks until the stream completes.
func (r *StreamTextResult) OutputError() error {
	r.Wait()
	return r.outputErr
}

// PartialOutputStream returns a channel of partial JSON snapshots during
// streaming. Each emission is a json.RawMessage representing the partial parse
// of the accumulated text so far. Emissions are delivered exactly once and in
// order. The channel is closed after the stream finishes and all emissions are
// delivered. If no Output is set, returns a closed channel.
func (r *StreamTextResult) PartialOutputStream() <-chan json.RawMessage {
	return r.partialOutputStream.stream()
}

// ElementStream returns a channel of complete validated array elements
// during streaming. Only produces values when the Output is in array mode.
// Elements are delivered exactly once and in order. The count carries over
// between steps: a later step delivers only the elements of its array past the
// number already delivered, as upstream does. The channel closes after
// generation ends and queued elements have been sent. If a BoundedArrayOutput
// maximum is exceeded in any step, the stream stops accepting new elements
// and closes after sending queued elements, without waiting for generation
// to end. ElementStreamError reports the overflow.
//
// Use one element consumer per result. Repeated calls (including those made by
// typed wrappers) read from the same channel, not independent copies.
func (r *StreamTextResult) ElementStream() <-chan json.RawMessage {
	return r.elementStream.stream()
}

// ElementStreamError reports an error wrapping [ErrInvalidOutputText] when the
// model produces more schema-validated elements than the maximum, and nil
// otherwise. If output is configured, it waits for overflow or the end of
// generation, not for the consumer to drain ElementStream. Like ElementStream,
// it needs a concurrent FullStream consumer. It does not report cancellation
// or errors converting elements to consumer-chosen types. Final output
// validation is reported separately by OutputError.
func (r *StreamTextResult) ElementStreamError() error {
	<-r.elementStream.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.elementStreamErr
}

// Err waits for completion and returns the invocation failure, if any.
// Recovered error events are observable on FullStream and OnError, not Err.
func (r *StreamTextResult) Err() error {
	r.Wait()
	return r.firstError
}

func (r *StreamTextResult) abortError() error {
	r.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.abortErr
}

// Helpers

func flattenSteps[T any](steps []StepResult, pick func(StepResult) []T) []T {
	count := 0
	for _, step := range steps {
		count += len(pick(step))
	}
	if count == 0 {
		return nil
	}
	flattened := make([]T, 0, count)
	for _, step := range steps {
		flattened = append(flattened, pick(step)...)
	}
	return flattened
}

func collectResponseMessages(initial []provider.Message, steps []StepResult) []provider.Message {
	var messages []provider.Message
	messages = append(messages, initial...)
	for _, step := range steps {
		messages = append(messages, step.Response.Messages...)
	}
	return messages
}

func generateConfigID(cfg *streamConfig) string {
	if cfg != nil && cfg.generateID != nil {
		return cfg.generateID()
	}
	return GenerateID()
}

func isApprovalNeeded(tool Tool, input json.RawMessage, opts ToolExecutionOptions) (bool, error) {
	if tool.NeedsApproval == nil {
		return false, nil
	}
	if tool.NeedsApproval.Check != nil {
		opts.Messages = slices.Clone(opts.Messages)
		return tool.NeedsApproval.Check(input, opts)
	}
	return tool.NeedsApproval.Required, nil
}

func resolveToolApprovalDecision(cfg *streamConfig, tool Tool, tc ToolCall, opts ToolExecutionOptions) (ToolApprovalDecision, error) {
	if cfg != nil {
		if cfg.toolApproval.generic != nil {
			decision, err := cfg.toolApproval.generic(ToolApprovalOptions{ToolCall: tc, Tools: cfg.tools, Messages: slices.Clone(opts.Messages), Context: opts.Context})
			return normalizeToolApprovalDecision(decision), err
		}
		if cfg.toolApproval.tools != nil {
			if policy, ok := cfg.toolApproval.tools[tc.ToolName]; ok {
				if policy.Check != nil {
					opts.Messages = slices.Clone(opts.Messages)
					decision, err := policy.Check(tc.Input, opts)
					return normalizeToolApprovalDecision(decision), err
				}
				return normalizeToolApprovalDecision(policy.Decision), nil
			}
		}
	}
	needed, err := isApprovalNeeded(tool, tc.Input, opts)
	if err != nil {
		return ToolApprovalDecision{}, err
	}
	if needed {
		return ToolApprovalDecision{Status: ToolApprovalUserApproval}, nil
	}
	return ToolApprovalDecision{Status: ToolApprovalNotApplicable}, nil
}

func normalizeToolApprovalDecision(decision ToolApprovalDecision) ToolApprovalDecision {
	if decision.Status == "" {
		decision.Status = ToolApprovalNotApplicable
	}
	return decision
}

// aggregateUsage always sets the totals; breakdowns stay nil when no step
// reported them.
func aggregateUsage(steps []StepResult) provider.Usage {
	total := addUsage(provider.Usage{}, provider.Usage{})
	for _, s := range steps {
		total = addUsage(total, s.Usage)
	}
	return total
}

func addUsage(total, next provider.Usage) provider.Usage {
	in, out := next.InputTokens, next.OutputTokens
	total.InputTokens.Total = addTokenCounts(total.InputTokens.Total, in.Total)
	if total.InputTokens.Total == nil {
		total.InputTokens.Total = new(0)
	}
	total.InputTokens.NoCache = addTokenCounts(total.InputTokens.NoCache, in.NoCache)
	total.InputTokens.CacheRead = addTokenCounts(total.InputTokens.CacheRead, in.CacheRead)
	total.InputTokens.CacheWrite = addTokenCounts(total.InputTokens.CacheWrite, in.CacheWrite)
	total.OutputTokens.Total = addTokenCounts(total.OutputTokens.Total, out.Total)
	if total.OutputTokens.Total == nil {
		total.OutputTokens.Total = new(0)
	}
	total.OutputTokens.Text = addTokenCounts(total.OutputTokens.Text, out.Text)
	total.OutputTokens.Reasoning = addTokenCounts(total.OutputTokens.Reasoning, out.Reasoning)
	return total
}

func addTokenCounts(a, b *int) *int {
	if a == nil && b == nil {
		return nil
	}
	var sum int
	if a != nil {
		sum += *a
	}
	if b != nil {
		sum += *b
	}
	return &sum
}

// appendToolResults appends the messages produced from the given step onto
// msgs, returning a new slice. It delegates the part-shape conversion to
// the public [ToResponseMessages] helper so that both the internal
// orchestration loop and external multi-step consumers share one
// implementation. Reasoning blocks (with their ProviderMetadata, including
// Anthropic's extended-thinking signature) are preserved across rounds.
func appendToolResults(msgs []provider.Message, step StepResult, toolOutcomes []ToolResult) []provider.Message {
	result := make([]provider.Message, len(msgs))
	copy(result, msgs)
	result = append(result, ToResponseMessages(buildResponseContent(step, toolOutcomes))...)
	return result
}

// buildResponseContent reconciles a step's outputs into the
// []provider.ContentPart input expected by [ToResponseMessages]. When the step
// has recorded provider content, that sequence is preserved and locally
// generated approvals, files, approval responses, and tool results are appended.
// Otherwise, manually constructed step state uses deterministic grouped order.
// Invalid tool-call inputs with non-object payloads are collapsed to {} so the
// model sees syntactically valid JSON on the next call.
func buildResponseContent(step StepResult, toolOutcomes []ToolResult) []provider.ContentPart {
	if len(step.responseContent) > 0 {
		existingApprovalRequests := make(map[string]bool, len(step.ToolApprovalRequests))
		for _, part := range step.responseContent {
			if part.Type == provider.ContentPartTypeToolApprovalRequest {
				existingApprovalRequests[part.ApprovalID] = true
			}
		}

		parts := make([]provider.ContentPart, 0, len(step.responseContent)+len(step.ToolApprovalRequests)+len(step.Files)+len(step.ToolApprovalResponses)+len(toolOutcomes))
		parts = append(parts, step.responseContent...)
		for _, ar := range step.ToolApprovalRequests {
			if existingApprovalRequests[ar.ApprovalID] {
				continue
			}
			parts = append(parts, provider.ContentPart{
				Type:            provider.ContentPartTypeToolApprovalRequest,
				ApprovalID:      ar.ApprovalID,
				ToolCallID:      ar.ToolCallID,
				ToolName:        ar.ToolName,
				Signature:       ar.Signature,
				Reason:          ar.Reason,
				IsAutomatic:     ar.IsAutomatic,
				ProviderOptions: providerMetadataToOptions(ar.ProviderMetadata),
			})
		}
		recordedFiles := 0
		for _, part := range step.responseContent {
			if part.Type == provider.ContentPartTypeFile {
				recordedFiles++
			}
		}
		for _, f := range step.Files[recordedFiles:] {
			parts = append(parts, provider.ContentPart{
				Type:      provider.ContentPartTypeFile,
				Data:      generatedFileData(f),
				MediaType: f.MediaType,
			})
		}
		for _, ar := range step.ToolApprovalResponses {
			approved := ar.Approved
			parts = append(parts, provider.ContentPart{
				Type:             provider.ContentPartTypeToolApprovalResponse,
				ApprovalID:       ar.ApprovalID,
				ToolCallID:       ar.ToolCallID,
				ToolName:         ar.ToolName,
				Approved:         &approved,
				Reason:           ar.Reason,
				ProviderExecuted: ar.ProviderExecuted,
				ProviderOptions:  providerMetadataToOptions(ar.ProviderMetadata),
			})
		}
		for _, tr := range toolOutcomes {
			if tr.ProviderExecuted || tr.Preliminary {
				continue
			}
			parts = append(parts, provider.ContentPart{
				Type:             provider.ContentPartTypeToolResult,
				ToolCallID:       tr.ToolCallID,
				ToolName:         tr.ToolName,
				Output:           toolResultOutput(tr),
				ProviderExecuted: false,
				ProviderOptions:  providerMetadataToOptions(tr.ProviderMetadata),
			})
		}
		return parts
	}

	var parts []provider.ContentPart

	for _, output := range step.Reasoning {
		switch reasoning := output.(type) {
		case ReasoningTextOutput:
			parts = append(parts, provider.ContentPart{
				Type:            provider.ContentPartTypeReasoning,
				Text:            reasoning.Text,
				ProviderOptions: providerMetadataToOptions(reasoning.ProviderMetadata),
			})
		case ReasoningFileOutput:
			parts = append(parts, provider.ContentPart{
				Type:            provider.ContentPartTypeReasoningFile,
				Data:            generatedFileData(reasoning.File),
				MediaType:       reasoning.File.MediaType,
				ProviderOptions: providerMetadataToOptions(reasoning.ProviderMetadata),
			})
		}
	}

	if step.Text != "" {
		parts = append(parts, provider.ContentPart{
			Type: provider.ContentPartTypeText,
			Text: step.Text,
		})
	}

	for _, f := range step.Files {
		parts = append(parts, provider.ContentPart{
			Type:      provider.ContentPartTypeFile,
			Data:      generatedFileData(f),
			MediaType: f.MediaType,
		})
	}

	// Index provider-executed results by ToolCallID so each call can be
	// emitted immediately followed by its result. Pre-grouped step state
	// (ToolCalls then ToolResults) loses the natural streaming order, so
	// we re-establish call/result adjacency here rather than relying on
	// [ToResponseMessages] to rewrite the input.
	inlineResults := make(map[string]ToolResult)
	for _, tr := range toolOutcomes {
		if tr.ProviderExecuted && !tr.Preliminary {
			inlineResults[tr.ToolCallID] = tr
		}
	}
	approvalRequests := make(map[string][]ToolApprovalRequest, len(step.ToolApprovalRequests))
	for _, ar := range step.ToolApprovalRequests {
		approvalRequests[ar.ToolCallID] = append(approvalRequests[ar.ToolCallID], ar)
	}

	for _, tc := range step.ToolCalls {
		input := tc.Input
		if tc.Invalid && !isJSONObject(input) {
			input = json.RawMessage(`{}`)
		}
		parts = append(parts, provider.ContentPart{
			Type:             provider.ContentPartTypeToolCall,
			ToolCallID:       tc.ToolCallID,
			ToolName:         tc.ToolName,
			Input:            input,
			ProviderExecuted: tc.ProviderExecuted,
			ProviderOptions:  providerMetadataToOptions(tc.ProviderMetadata),
		})
		for _, ar := range approvalRequests[tc.ToolCallID] {
			parts = append(parts, provider.ContentPart{
				Type:            provider.ContentPartTypeToolApprovalRequest,
				ApprovalID:      ar.ApprovalID,
				ToolCallID:      ar.ToolCallID,
				ToolName:        ar.ToolName,
				Signature:       ar.Signature,
				Reason:          ar.Reason,
				IsAutomatic:     ar.IsAutomatic,
				ProviderOptions: providerMetadataToOptions(ar.ProviderMetadata),
			})
		}
		if tr, ok := inlineResults[tc.ToolCallID]; ok {
			parts = append(parts, provider.ContentPart{
				Type:             provider.ContentPartTypeToolResult,
				ToolCallID:       tr.ToolCallID,
				ToolName:         tr.ToolName,
				Output:           toolResultOutput(tr),
				ProviderExecuted: true,
				ProviderOptions:  providerMetadataToOptions(tr.ProviderMetadata),
			})
		}
	}

	// Approval responses populated here come from in-step automatic
	// approve/deny decisions in executeTools. Resume-resolved approvals
	// (handled by resolveToolApprovals before the first model call) intentionally
	// do not populate step.ToolApprovalResponses, so this loop never duplicates
	// the resume-handled responses already written into the prompt.
	for _, ar := range step.ToolApprovalResponses {
		approved := ar.Approved
		parts = append(parts, provider.ContentPart{
			Type:             provider.ContentPartTypeToolApprovalResponse,
			ApprovalID:       ar.ApprovalID,
			ToolCallID:       ar.ToolCallID,
			ToolName:         ar.ToolName,
			Approved:         &approved,
			Reason:           ar.Reason,
			ProviderExecuted: ar.ProviderExecuted,
			ProviderOptions:  providerMetadataToOptions(ar.ProviderMetadata),
		})
	}
	for _, tr := range toolOutcomes {
		if tr.ProviderExecuted || tr.Preliminary {
			continue
		}
		parts = append(parts, provider.ContentPart{
			Type:             provider.ContentPartTypeToolResult,
			ToolCallID:       tr.ToolCallID,
			ToolName:         tr.ToolName,
			Output:           toolResultOutput(tr),
			ProviderExecuted: false,
			ProviderOptions:  providerMetadataToOptions(tr.ProviderMetadata),
		})
	}

	return parts
}

func toolResultOutput(tr ToolResult) *provider.ToolResultOutput {
	if tr.ModelOutput != nil {
		return tr.ModelOutput
	}
	if tr.IsError {
		return &provider.ToolResultOutput{
			Type: provider.ToolOutputErrorJSON,
			JSON: tr.Output,
		}
	}
	var text string
	if err := json.Unmarshal(tr.Output, &text); err == nil {
		return &provider.ToolResultOutput{
			Type: provider.ToolOutputText,
			Text: text,
		}
	}
	return &provider.ToolResultOutput{
		Type: provider.ToolOutputJSON,
		JSON: tr.Output,
	}
}

func toolResultError(result json.RawMessage) error {
	var text string
	if err := json.Unmarshal(result, &text); err == nil {
		return errors.New(text)
	}
	return errors.New(string(result))
}

func isJSONObject(data json.RawMessage) bool {
	for _, b := range data {
		switch b {
		case ' ', '\t', '\n', '\r':
			continue
		case '{':
			return true
		default:
			return false
		}
	}
	return false
}

func uiToolDynamic(toolName string, dynamic *bool, toolTypes map[string]UserToolType) *bool {
	toolType, known := toolTypes[toolName]
	if !known {
		return dynamic
	}
	if toolType == UserToolDynamic {
		value := true
		return &value
	}
	return nil
}

func isInputStartDynamic(toolName string, providerDynamic *bool, tools map[string]Tool) *bool {
	if providerDynamic != nil {
		return providerDynamic
	}
	dynamic := tools[toolName].Type == UserToolDynamic
	return &dynamic
}

func isDynamic(toolName string, providerDynamic *bool, tools map[string]Tool) *bool {
	t, known := tools[toolName]
	if !known {
		if providerDynamic != nil {
			return providerDynamic
		}
		dynamic := false
		return &dynamic
	}
	if t.Type == UserToolDynamic {
		d := true
		return &d
	}
	return nil
}

func buildContent(step StepResult, toolOutcomes []ToolResult) []ContentPart {
	if len(step.responseContent) > 0 {
		return buildRecordedContent(step, toolOutcomes)
	}
	return buildGroupedContent(step, toolOutcomes)
}

func buildRecordedContent(step StepResult, toolOutcomes []ToolResult) []ContentPart {
	toolCalls := make(map[string]ToolCall, len(step.ToolCalls))
	for _, call := range step.ToolCalls {
		toolCalls[call.ToolCallID] = call
	}
	toolResults := make(map[string][]ToolResult, len(toolOutcomes))
	for _, result := range toolOutcomes {
		if !result.Preliminary {
			toolResults[result.ToolCallID] = append(toolResults[result.ToolCallID], result)
		}
	}
	approvalRequests := make(map[string]ToolApprovalRequest, len(step.ToolApprovalRequests))
	for _, request := range step.ToolApprovalRequests {
		approvalRequests[request.ApprovalID] = request
	}

	var parts []ContentPart
	seenCalls := make(map[string]bool, len(step.ToolCalls))
	seenResults := make(map[string]int, len(toolOutcomes))
	seenRequests := make(map[string]bool, len(step.ToolApprovalRequests))
	var recordedResponses int
	for index, recorded := range step.responseContent {
		switch recorded.Type {
		case provider.ContentPartTypeText:
			parts = append(parts, TextContent{Text: recorded.Text, Citations: cloneCitations(step.responseCitations[index]), ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions)})
		case provider.ContentPartTypeReasoning:
			parts = append(parts, ReasoningContent{Text: recorded.Text, ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions)})
		case provider.ContentPartTypeFile:
			parts = append(parts, FileContent{
				File:             generatedFileFromDataContent(recorded.Data, recorded.MediaType),
				ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions),
			})
		case provider.ContentPartTypeReasoningFile:
			parts = append(parts, ReasoningFileContent{
				File:             generatedFileFromDataContent(recorded.Data, recorded.MediaType),
				ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions),
			})
		case provider.ContentPartTypeSource:
			parts = append(parts, SourceContent{Source: Source{
				SourceType:       recorded.SourceType,
				ID:               recorded.ID,
				URL:              recorded.URL,
				Title:            recorded.Title,
				MediaType:        recorded.MediaType,
				Filename:         inputFilenameValue(recorded.Filename),
				ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions),
			}})
		case provider.ContentPartTypeCustom:
			parts = append(parts, CustomContent{
				Kind:             recorded.Kind,
				ProviderMetadata: optionsToProviderMetadata(recorded.ProviderOptions),
			})
		case provider.ContentPartTypeToolCall:
			call, ok := toolCalls[recorded.ToolCallID]
			if !ok {
				continue
			}
			seenCalls[call.ToolCallID] = true
			parts = append(parts, toolCallContent(call))
		case provider.ContentPartTypeToolResult:
			index := seenResults[recorded.ToolCallID]
			results := toolResults[recorded.ToolCallID]
			if index >= len(results) {
				continue
			}
			seenResults[recorded.ToolCallID] = index + 1
			parts = append(parts, toolResultContent(results[index]))
		case provider.ContentPartTypeToolApprovalRequest:
			request, ok := approvalRequests[recorded.ApprovalID]
			if !ok {
				continue
			}
			seenRequests[request.ApprovalID] = true
			parts = append(parts, ToolApprovalRequestContent{ToolApprovalRequest: request})
		case provider.ContentPartTypeToolApprovalResponse:
			parts = append(parts, ToolApprovalResponseContent{ToolApprovalResponse: step.ToolApprovalResponses[recordedResponses]})
			recordedResponses++
		}
	}

	for _, call := range step.ToolCalls {
		if !seenCalls[call.ToolCallID] {
			parts = append(parts, toolCallContent(call))
		}
	}
	for _, request := range step.ToolApprovalRequests {
		if !seenRequests[request.ApprovalID] {
			parts = append(parts, ToolApprovalRequestContent{ToolApprovalRequest: request})
		}
	}
	for _, response := range step.ToolApprovalResponses[recordedResponses:] {
		parts = append(parts, ToolApprovalResponseContent{ToolApprovalResponse: response})
	}
	for _, result := range toolOutcomes {
		if result.Preliminary {
			continue
		}
		index := seenResults[result.ToolCallID]
		if index > 0 {
			seenResults[result.ToolCallID] = index - 1
			continue
		}
		parts = append(parts, toolResultContent(result))
	}
	return parts
}

func buildGroupedContent(step StepResult, toolOutcomes []ToolResult) []ContentPart {
	var parts []ContentPart
	for _, output := range step.Reasoning {
		switch reasoning := output.(type) {
		case ReasoningTextOutput:
			parts = append(parts, ReasoningContent(reasoning))
		case ReasoningFileOutput:
			parts = append(parts, ReasoningFileContent(reasoning))
		}
	}
	if step.Text != "" {
		parts = append(parts, TextContent{Text: step.Text})
	}
	requestsByToolCallID := make(map[string][]ToolApprovalRequest, len(step.ToolApprovalRequests))
	for _, ar := range step.ToolApprovalRequests {
		requestsByToolCallID[ar.ToolCallID] = append(requestsByToolCallID[ar.ToolCallID], ar)
	}
	responsesByToolCallID := make(map[string][]ToolApprovalResponse, len(step.ToolApprovalResponses))
	for _, ar := range step.ToolApprovalResponses {
		responsesByToolCallID[ar.ToolCallID] = append(responsesByToolCallID[ar.ToolCallID], ar)
	}
	resultsByToolCallID := make(map[string][]ToolResult, len(toolOutcomes))
	for _, tr := range toolOutcomes {
		if !tr.Preliminary {
			resultsByToolCallID[tr.ToolCallID] = append(resultsByToolCallID[tr.ToolCallID], tr)
		}
	}
	seenToolCallID := make(map[string]bool, len(step.ToolCalls))
	for _, tc := range step.ToolCalls {
		seenToolCallID[tc.ToolCallID] = true
		parts = append(parts, toolCallContent(tc))
		for _, ar := range requestsByToolCallID[tc.ToolCallID] {
			parts = append(parts, ToolApprovalRequestContent{ToolApprovalRequest: ar})
		}
		for _, ar := range responsesByToolCallID[tc.ToolCallID] {
			parts = append(parts, ToolApprovalResponseContent{ToolApprovalResponse: ar})
		}
		for _, tr := range resultsByToolCallID[tc.ToolCallID] {
			parts = append(parts, toolResultContent(tr))
		}
	}
	for _, ar := range step.ToolApprovalRequests {
		if seenToolCallID[ar.ToolCallID] {
			continue
		}
		parts = append(parts, ToolApprovalRequestContent{ToolApprovalRequest: ar})
	}
	for _, ar := range step.ToolApprovalResponses {
		if seenToolCallID[ar.ToolCallID] {
			continue
		}
		parts = append(parts, ToolApprovalResponseContent{ToolApprovalResponse: ar})
	}
	for _, tr := range toolOutcomes {
		if tr.Preliminary || seenToolCallID[tr.ToolCallID] {
			continue
		}
		parts = append(parts, toolResultContent(tr))
	}
	for _, src := range step.Sources {
		parts = append(parts, SourceContent{Source: src})
	}
	for _, f := range step.Files {
		parts = append(parts, FileContent{File: f})
	}
	return parts
}

func toolCallContent(call ToolCall) ToolCallContent {
	return ToolCallContent{
		ToolCallID:       call.ToolCallID,
		ToolName:         call.ToolName,
		Input:            call.Input,
		Invalid:          call.Invalid,
		Error:            call.Error,
		ProviderExecuted: call.ProviderExecuted,
		Dynamic:          call.Dynamic,
		Title:            call.Title,
		ProviderMetadata: call.ProviderMetadata,
	}
}

func toolResultContent(result ToolResult) ContentPart {
	if result.IsError {
		var errorValue any = result.Error
		if result.ProviderExecuted && len(result.Output) > 0 {
			errorValue = append(json.RawMessage(nil), result.Output...)
		} else if errorValue == nil {
			errorValue = toolResultError(result.Output)
		}
		return ToolErrorContent{
			ToolCallID:       result.ToolCallID,
			ToolName:         result.ToolName,
			Input:            result.Input,
			Error:            errorValue,
			ProviderExecuted: result.ProviderExecuted,
			Dynamic:          result.Dynamic,
			Title:            result.Title,
			ProviderMetadata: result.ProviderMetadata,
		}
	}
	return ToolResultContent{
		ToolCallID:       result.ToolCallID,
		ToolName:         result.ToolName,
		Input:            result.Input,
		Output:           result.Output,
		ProviderExecuted: result.ProviderExecuted,
		Dynamic:          result.Dynamic,
		Preliminary:      result.Preliminary,
		Title:            result.Title,
		ProviderMetadata: result.ProviderMetadata,
	}
}
