package agentobservability

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"go.opentelemetry.io/otel/trace"
)

// SpanNameHooksPreflight is the OTel span name HooksMiddleware emits for each
// EvaluateHook call. It is the only span this package opens directly: the
// agento11y client owns the canonical generation span (gen_ai.* semantic
// conventions plus agento11y.generation.id) via StartGeneration /
// StartStreamingGeneration, and this middleware does not wrap or duplicate it.
const SpanNameHooksPreflight = "aisdk.hooks.preflight"

// Span attribute keys carried by the hooks preflight span. ai-sdk owns these
// keys; the agento11y SDK neither produces nor reads them.
const (
	SpanAttrHooksResult = "aisdk.hooks.result"
	SpanAttrHooksAction = "aisdk.hooks.action"
	SpanAttrHooksRuleID = "aisdk.hooks.rule_id"
)

// streamRecordingBuffer is the bounded channel capacity used when teeing the
// inner model's stream. Sized to match the buffering established providers
// use internally (e.g. the anthropic provider streams via a 64-deep channel).
const streamRecordingBuffer = 64

// tracerName is the instrumentation library name reported on every span this
// middleware opens (currently only the hooks preflight span).
const tracerName = "github.com/grafana/ai-sdk/middleware/agentobservability"

// nilContextProviderLogger ensures the "ContextProvider is nil" warning is
// emitted at most once per process for the entire middleware module, not
// per-instance. Both Recording and Hooks share the same flag.
var nilContextProviderLogger sync.Once

// RecordingMiddleware returns a middleware that records every call through
// the wrapped model as an Agent Observability generation. The Generate path records on
// success or call error; the Stream path tees the result channel, observes
// each part via a StreamRecorder, and records the assembled Generation when
// upstream closes or the request context is canceled.
//
// A stream that carries several response segments, each ending in its own
// PartFinish, records one Generation covering all of them. A finish does not
// end the recording, so the Generation is enqueued before the tee channel
// closes rather than before the finish is forwarded. Consumers that close or
// shut down the shared agento11y client after reading a finish must drain the
// stream to EOF or wait for RecordingOptions.OnRecordComplete first. A
// consumer that stops at finish and cancels still records the finished
// segments without a cancellation error.
//
// This middleware does NOT open its own OTel span. The agento11y client's
// StartGeneration / StartStreamingGeneration already opens the canonical
// generation span using gen_ai.* semantic conventions; wrapping that span
// would duplicate every attribute. Error states reach the trace via
// recorder.SetCallError, which agento11y stamps onto its span as
// error.type / error.category.
//
// Resolution rules:
//   - opts.ClientResolver(ctx) == nil OR opts.ClientResolver == nil → the
//     call passes through unchanged, no Generation is recorded.
//   - opts.ContextProvider == nil → a single Warn is emitted via log.Default
//     once per process; recording still proceeds using agento11y.*FromContext
//     fallbacks.
//
// The middleware never mutates the request params or result payload.
func RecordingMiddleware(opts RecordingOptions) middleware.Middleware {
	return middleware.Middleware{
		WrapGenerate: func(ctx context.Context, p middleware.WrapGenerateParams) (*provider.GenerateResult, error) {
			return wrapRecordingGenerate(ctx, opts, p)
		},
		WrapStream: func(ctx context.Context, p middleware.WrapStreamParams) (*provider.StreamResult, error) {
			return wrapRecordingStream(ctx, opts, p)
		},
	}
}

func wrapRecordingGenerate(ctx context.Context, opts RecordingOptions, p middleware.WrapGenerateParams) (*provider.GenerateResult, error) {
	// Resolve the client first so consumers without Agent Observability
	// don't trip the once-per-process "ContextProvider is nil" warning on
	// every request — the warning is only meaningful when recording would
	// otherwise proceed.
	client := resolveClient(ctx, opts.ClientResolver)
	if client == nil {
		return p.DoGenerate(ctx)
	}
	complete := sync.OnceFunc(func() { reportRecordComplete(opts.OnRecordComplete) })
	defer complete()

	ctxInfo := resolveContextInfo(ctx, opts.ContextProvider)
	start := buildGenerationStart(ctx, p.Model.Provider(), p.Model.ModelID(), ctxInfo, opts.ContextSource)
	recordingCtx := recordingContext(ctx, opts.ContextSource)
	startedCtx, recorder := client.StartGeneration(recordingCtx, start)
	ctx = trace.ContextWithSpan(ctx, trace.SpanFromContext(startedCtx))
	defer finishRecordingAndComplete(recorder, opts.OnRecordError, complete)

	result, err := p.DoGenerate(ctx)
	if err != nil {
		recordImmediateError(recorder, err, p.Params, ctxInfo, start, opts)
		return nil, err
	}

	generation := mapGenerateResultWithIdentity(p.Params, result, ctxInfo, start, opts.IdentitySource)
	var finishReason provider.FinishReason
	if result != nil {
		finishReason = result.FinishReason
	}
	recorder.SetResult(filterGeneration(generation, start, finishReason, nil, opts.GenerationFilter), nil)
	return result, nil
}

func recordImmediateError(recorder *agento11y.GenerationRecorder, err error, params provider.CallOptions, ctxInfo ContextInfo, start agento11y.GenerationStart, opts RecordingOptions) {
	recorder.SetCallError(err)
	generation := agento11y.Generation{Model: start.Model}
	defer func() {
		_ = recover()
		recorder.SetResult(filterGeneration(generation, start, provider.FinishReason{}, err, opts.GenerationFilter), nil)
	}()

	mapped := mapGenerateResultWithIdentity(params, nil, ctxInfo, start, opts.IdentitySource)
	mapped.Model = start.Model
	if agento11y.ValidateGeneration(mapped) == nil {
		generation = mapped
	}
}

func wrapRecordingStream(ctx context.Context, opts RecordingOptions, p middleware.WrapStreamParams) (*provider.StreamResult, error) {
	// See wrapRecordingGenerate for the resolve-client-first rationale.
	client := resolveClient(ctx, opts.ClientResolver)
	if client == nil {
		return p.DoStream(ctx)
	}
	complete := sync.OnceFunc(func() { reportRecordComplete(opts.OnRecordComplete) })
	completionTransferred := false
	defer func() {
		if !completionTransferred {
			complete()
		}
	}()

	ctxInfo := resolveContextInfo(ctx, opts.ContextProvider)
	start := buildGenerationStart(ctx, p.Model.Provider(), p.Model.ModelID(), ctxInfo, opts.ContextSource)
	recordingCtx := recordingContext(ctx, opts.ContextSource)
	startedCtx, recorder := client.StartStreamingGeneration(recordingCtx, start)
	streamCtx := trace.ContextWithSpan(ctx, trace.SpanFromContext(startedCtx))

	upstream, err := p.DoStream(streamCtx)
	if err != nil {
		recordImmediateError(recorder, err, p.Params, ctxInfo, start, opts)
		finishRecordingAndComplete(recorder, opts.OnRecordError, complete)
		return nil, err
	}

	streamRec := NewStreamRecorder(start, p.Params)
	streamRec.identitySource = opts.IdentitySource
	if upstream == nil {
		recorder.SetResult(filterGeneration(streamRec.Generation(), start, provider.FinishReason{}, nil, opts.GenerationFilter), nil)
		finishRecordingAndComplete(recorder, opts.OnRecordError, complete)
		return nil, nil
	}
	teeCh := make(chan provider.StreamPart, streamRecordingBuffer)
	teeResult := &provider.StreamResult{
		Stream:   teeCh,
		Request:  upstream.Request,
		Response: upstream.Response,
	}

	completionTransferred = true
	go runStreamTee(streamCtx, upstream.Stream, teeCh, streamRec, recorder, ctxInfo, opts.StreamDrainTimeout, opts.GenerationFilter, opts.OnRecordError, complete)
	return teeResult, nil
}

type contextWithoutValues struct {
	context.Context
}

func (contextWithoutValues) Value(any) any { return nil }

func recordingContext(ctx context.Context, source ContextSource) context.Context {
	if source != ContextProvidedOnly || ctx == nil {
		return ctx
	}
	isolated := context.Context(contextWithoutValues{Context: ctx})
	if spanContext := trace.SpanContextFromContext(ctx); spanContext.IsValid() {
		isolated = trace.ContextWithSpanContext(isolated, spanContext)
	}
	return isolated
}

// runStreamTee shuttles parts from the inner-model stream to the consumer
// while observing each event through the StreamRecorder. A stream may carry
// several response segments, each ending in a PartFinish; every segment is
// observed into one generation. The recorder ends once upstream closes or the
// request context ends, before the consumer channel closes.
//
// When the context ends after a finish, the generation records the state
// captured at the last finish, completed when that finish was observed, unless
// a provider error followed it. Cancellation or timeout is the call error only
// when no finish was observed; otherwise the latest provider error is.
func runStreamTee(
	ctx context.Context,
	upstream <-chan provider.StreamPart,
	tee chan<- provider.StreamPart,
	streamRec *StreamRecorder,
	recorder *agento11y.GenerationRecorder,
	ctxInfo ContextInfo,
	drainTimeout time.Duration,
	generationFilter GenerationFilter,
	onRecordError RecordErrorHandler,
	onRecordComplete RecordCompleteHandler,
) {
	var recordErr error
	finalized := false
	finishSeen := false
	var snapshot *streamState
	captureSnapshot := func() {
		snapshot = nil
		defer streamrecover.Recover(func() {})
		state := streamRec.currentState()
		state.completedAt = time.Now().UTC()
		snapshot = &state
	}
	finalize := func(contextEnded bool) {
		finalized = true
		defer streamrecover.Recover(func() {})
		var state streamState
		var callErr error
		switch {
		case contextEnded && !finishSeen:
			state = streamRec.currentState()
			callErr = ctx.Err()
		case contextEnded && snapshot != nil:
			state = *snapshot
			callErr = state.callError
		default:
			state = streamRec.currentState()
			callErr = state.callError
		}
		if !state.firstChunkAt.IsZero() {
			recorder.SetFirstTokenAt(state.firstChunkAt)
		}
		if callErr != nil {
			recorder.SetCallError(callErr)
		}

		gen := streamRec.generationFrom(state)
		// Carry caller-supplied identity into the final Generation in case the
		// seed got normalized away by the recorder.
		if gen.UserID == "" {
			gen.UserID = ctxInfo.UserID
		}
		if gen.AgentName == "" {
			gen.AgentName = ctxInfo.AgentName
		}
		if gen.AgentVersion == "" {
			gen.AgentVersion = ctxInfo.AgentVersion
		}
		recorder.SetResult(filterGeneration(gen, streamRec.seed, state.finishReasonValue(), callErr, generationFilter), nil)
		recordErr = endRecording(recorder)
	}
	defer func() {
		// Lifecycle callbacks run only after close so consumer callbacks cannot
		// delay downstream completion.
		if !finalized {
			finalized = true
			recordErr = endRecording(recorder)
		}
		close(tee)
		reportRecordComplete(onRecordComplete)
		reportRecordError(recordErr, onRecordError)
	}()

	canceled := false
streamLoop:
	for {
		if drainTimeout > 0 && ctx.Err() != nil {
			canceled = true
			break streamLoop
		}
		select {
		case part, ok := <-upstream:
			if !ok {
				canceled = ctx.Err() != nil
				break streamLoop
			}
			streamRec.Observe(part)
			switch {
			case part.Type == provider.PartFinish:
				finishSeen = true
				captureSnapshot()
			case part.Type == provider.PartError && part.APICallError != nil:
				snapshot = nil
			}
			if drainTimeout > 0 && ctx.Err() != nil {
				canceled = true
				break streamLoop
			}

			select {
			case tee <- part:
			case <-ctx.Done():
				canceled = true
				break streamLoop
			}
		case <-ctx.Done():
			canceled = true
			break streamLoop
		}
	}

	if canceled && drainTimeout > 0 {
		deadline := time.Now().Add(drainTimeout)
		go drainStreamUntil(upstream, deadline)
	}
	finalize(canceled)
}

func filterGeneration(generation agento11y.Generation, start agento11y.GenerationStart, finishReason provider.FinishReason, callErr error, filter GenerationFilter) (filtered agento11y.Generation) {
	if filter == nil {
		return generation
	}
	filtered = agento11y.Generation{Model: start.Model}
	defer func() {
		if recover() != nil {
			filtered = agento11y.Generation{Model: start.Model}
		}
	}()
	return filter(GenerationFilterInput{Generation: generation, FinishReason: finishReason, Canceled: errors.Is(callErr, context.Canceled)})
}

func finishRecording(recorder *agento11y.GenerationRecorder, onError RecordErrorHandler) {
	reportRecordError(endRecording(recorder), onError)
}

func finishRecordingAndComplete(recorder *agento11y.GenerationRecorder, onError RecordErrorHandler, onComplete RecordCompleteHandler) {
	recordErr := endRecording(recorder)
	reportRecordComplete(onComplete)
	reportRecordError(recordErr, onError)
}

func endRecording(recorder *agento11y.GenerationRecorder) error {
	recorder.End()
	return recorder.Err()
}

func reportRecordError(err error, onError RecordErrorHandler) {
	if onError == nil || err == nil {
		return
	}
	defer func() { _ = recover() }()
	onError(err)
}

func reportRecordComplete(onComplete RecordCompleteHandler) {
	if onComplete == nil {
		return
	}
	defer func() { _ = recover() }()
	onComplete()
}

func drainStreamUntil(upstream <-chan provider.StreamPart, deadline time.Time) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for time.Now().Before(deadline) {
		select {
		case _, ok := <-upstream:
			if !ok {
				return
			}
		case <-timer.C:
			return
		}
	}
}

// resolveClient returns the *agento11y.Client for the request, treating a
// nil resolver and a nil return value identically (both → no recording).
func resolveClient(ctx context.Context, resolver ClientResolver) *agento11y.Client {
	if resolver == nil {
		return nil
	}
	return resolver(ctx)
}

// resolveContextInfo invokes the consumer's ContextProvider for the request.
// A nil provider produces a zero ContextInfo plus a once-per-process warning
// so operators notice the missing wiring early.
func resolveContextInfo(ctx context.Context, provider ContextProvider) ContextInfo {
	if provider == nil {
		nilContextProviderLogger.Do(func() {
			log.Println("agentobservability: ContextProvider is nil; generation rows will be missing per-request metadata. " +
				"Configure WrapOptions.ContextProvider to populate tenant_id, user_id, and tags.")
		})
		return ContextInfo{}
	}
	return provider(ctx)
}

// resetNilContextProviderLoggerForTest re-arms the once-per-process warning.
// Used by tests; not part of the public API.
func resetNilContextProviderLoggerForTest() {
	nilContextProviderLogger = sync.Once{}
}
