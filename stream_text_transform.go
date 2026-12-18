package aisdk

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/grafana/ai-sdk/provider"
)

// StreamTextTransform creates one transformer per streaming invocation.
type StreamTextTransform func(StreamTextTransformOptions) StreamTextTransformer

// StreamTextTransformOptions describes the original input to the transform chain.
type StreamTextTransformOptions struct {
	// Tools is the read-only, non-nil configured tool set, before per-step selection.
	Tools ToolSet
	// StopStream cancels the source without dropping the current transform's emissions.
	// Call it synchronously from a hook. It does not cancel the hook context or
	// synthesize terminal parts. Forward or emit matching boundaries to finish a step.
	StopStream func()
}

// StreamTextTransformer can forward, replace, expand, drop, or buffer parts.
// Treat input parts and referenced data as read-only. Call emit only while the
// hook is running, on the same goroutine. Preserve lifecycle boundaries and
// emit buffered step content before forwarding its finish-step boundary.
type StreamTextTransformer struct {
	// Transform processes one part. A nil hook forwards the part unchanged.
	Transform func(ctx context.Context, part TextStreamPart, emit func(TextStreamPart)) error
	// Flush runs at clean closure and graceful stop, but not on cancellation or
	// failure. Its emissions pass through any remaining transforms.
	Flush func(ctx context.Context, emit func(TextStreamPart)) error
}

// WithStreamTransforms appends post-orchestration transforms in execution order.
// Transformed parts feed streaming results and continuation history. Original
// tool calls and outcomes still control execution and continuation eligibility.
func WithStreamTransforms(transforms ...StreamTextTransform) StreamOption {
	factories := slices.Clone(transforms)
	return streamOnlyOption{fn: func(cfg *streamConfig) {
		cfg.transforms = append(cfg.transforms, factories...)
	}}
}

type streamTransforms struct {
	ctx           context.Context
	hookCtx       context.Context
	cancelHooks   context.CancelFunc
	cancelSource  context.CancelFunc
	sourceGate    sync.Once
	result        *StreamTextResult
	output        Output
	include       *Include
	stages        []StreamTextTransformer
	publish       func(TextStreamPart)
	projection    *transformedStep
	finishPart    *StreamFinish
	sourceUsage   provider.Usage
	stopped       bool
	flushed       bool
	terminalError error
	err           error
}

func newStreamTransforms(ctx context.Context, cancelSource context.CancelFunc, r *StreamTextResult, cfg *streamConfig) *streamTransforms {
	hookCtx, cancelHooks := context.WithCancel(ctx)
	p := &streamTransforms{ctx: ctx, hookCtx: hookCtx, cancelHooks: cancelHooks, cancelSource: cancelSource, result: r, output: cfg.output, include: cfg.include}
	p.publish = func(part TextStreamPart) {
		event, isError := part.(StreamError)
		terminal := isError && p.terminalError != nil && hasTerminalErrorCause(event.Error, p.terminalError)
		if terminal && event.Error == p.terminalError {
			event.Error = errors.Unwrap(p.terminalError)
			part = event
		}
		r.publish(part)
		if cfg.onChunk != nil {
			cfg.onChunk(OnChunkState{Chunk: part})
		}
		if terminal {
			r.recordStreamError(event.Error)
		}
		if isError && cfg.onError != nil {
			cfg.onError(event.Error)
		}
	}
	tools := make(ToolSet, len(cfg.tools))
	maps.Copy(tools, cfg.tools)
	options := StreamTextTransformOptions{Tools: tools, StopStream: func() {
		p.sourceGate.Do(func() {
			p.stopped = true
			cancelSource()
		})
	}}
	for _, factory := range cfg.transforms {
		if factory != nil {
			p.stages = append(p.stages, factory(options))
		}
	}
	return p
}

func (p *streamTransforms) emit(part TextStreamPart) {
	if !p.stopped {
		p.apply(0, part)
	}
}

func (p *streamTransforms) emitTerminalError(err error) {
	p.terminalError = fmt.Errorf("%w", err)
	p.emit(StreamError{Error: p.terminalError})
}

func hasTerminalErrorCause(err, terminalError error) bool {
	for err != nil {
		if err == terminalError {
			return true
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, cause := range joined.Unwrap() {
				if hasTerminalErrorCause(cause, terminalError) {
					return true
				}
			}
			return false
		}
		err = errors.Unwrap(err)
	}
	return false
}

func (p *streamTransforms) apply(index int, part TextStreamPart) {
	if p.err != nil || p.ctx.Err() != nil {
		return
	}
	for ; index < len(p.stages); index++ {
		if apply := p.stages[index].Transform; apply != nil {
			if err := apply(p.hookCtx, part, func(next TextStreamPart) { p.apply(index+1, next) }); err != nil {
				p.fail(fmt.Errorf("aisdk: stream transform %d: %w", index+1, err))
			}
			return
		}
	}
	p.record(part)
}

func (p *streamTransforms) fail(err error) {
	if p.err == nil {
		p.err = err
		p.sourceGate.Do(p.cancelSource)
		p.cancelHooks()
	}
}

func (p *streamTransforms) flush() {
	if p.flushed {
		return
	}
	p.flushed = true
	for i, stage := range p.stages {
		if p.err != nil || p.ctx.Err() != nil {
			return
		}
		if stage.Flush != nil {
			if err := stage.Flush(p.hookCtx, func(part TextStreamPart) { p.apply(i+1, part) }); err != nil {
				p.fail(fmt.Errorf("aisdk: flushing stream transform %d: %w", i+1, err))
			}
		}
	}
}

func (p *streamTransforms) record(part TextStreamPart) {
	switch event := part.(type) {
	case nil:
		p.fail(errors.New("aisdk: stream transform emitted a nil part"))
		return
	case *StreamStartStep:
		if event == nil {
			p.record(nil)
		} else {
			p.record(*event)
		}
		return
	case StreamStartStep:
		event.Request = p.include.filterStepRequest(event.Request)
		part = event
	case StreamFinish:
		if p.finishPart != nil || (p.projection != nil && !p.projection.finished) {
			p.fail(errors.New("aisdk: stream transform emitted an unexpected finish"))
			return
		}
		p.finishPart = &event
		return
	}
	if p.projection != nil {
		if err := p.projection.record(p.result, p.output, part, p.publish); err != nil {
			p.fail(err)
		}
		return
	}
	p.publish(part)
}

func (p *streamTransforms) endStep(raw stepDraft, outcome stepStreamOutcome, tools ToolSet) (StepResult, bool, error) {
	step := p.projection
	if p.stopped {
		p.flush()
		if p.err == nil && p.ctx.Err() == nil {
			step.flushOutput(p.publish)
		}
	}
	p.projection = nil
	if p.err != nil {
		return StepResult{}, false, p.err
	}
	if step.finished {
		result, err := step.result(p.ctx, raw, tools)
		return result, err == nil, err
	}
	if !p.stopped && p.ctx.Err() == nil && (outcome.completed || outcome.terminated || outcome.hasOutput) {
		return StepResult{}, false, fmt.Errorf("%w: stream transform ended without a recorded step", ErrNoOutputGenerated)
	}
	return StepResult{}, false, nil
}

func (p *streamTransforms) finish(source *StreamFinish) *StreamFinish {
	if source != nil && !p.stopped {
		p.emit(*source)
	}
	p.flush()
	if p.err != nil || p.ctx.Err() != nil {
		return nil
	}
	if p.finishPart != nil {
		if p.finishPart.TotalUsage == nil {
			usage := aggregateUsage(nil)
			p.finishPart.TotalUsage = &usage
		}
	} else if source != nil && !p.stopped {
		p.fail(fmt.Errorf("%w: stream transform ended without a finish part", ErrNoOutputGenerated))
	}
	return p.finishPart
}
