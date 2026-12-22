package execution

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/provider"
)

// Config configures a [Runtime].
type Config struct {
	Selector RequestSelector
	// Compose, when set, composes the model each call invokes from its
	// selection. Without it, a call invokes the selected model.
	Compose ModelComposer
	Limits  Limits
	// RequestBudget bounds selection and execution without extending an incoming
	// deadline. Zero uses only the incoming deadline, if present.
	RequestBudget time.Duration
	// ObserveTermination, if set, reports an observed execution context ending
	// at most once per call, before or during teardown.
	ObserveTermination func(context.Context, Termination)
	// ConfiguredAPIKeys are provider and exporter credentials redacted from native
	// failure summaries.
	ConfiguredAPIKeys []string `json:"-"`
}

// Runtime selects and invokes models for one adapter. It is immutable and safe
// for concurrent use.
type Runtime struct {
	selector           RequestSelector
	compose            ModelComposer
	limits             Limits
	redactor           SummaryRedactor
	requestBudget      time.Duration
	observeTermination func(context.Context, Termination)
}

var (
	errNilSelector          = errors.New("execution: selector is nil")
	errInternal             = errors.New("execution: internal failure")
	errRequestBudget        = errors.New("execution: inference request budget exhausted")
	errInvalidRequestBudget = errors.New("execution: request budget must not be negative")
)

// New constructs a runtime.
func New(config Config) (*Runtime, error) {
	if config.Selector == nil {
		return nil, errNilSelector
	}
	if config.RequestBudget < 0 {
		return nil, errInvalidRequestBudget
	}
	if err := config.Limits.validate(); err != nil {
		return nil, err
	}
	return &Runtime{
		selector:           config.Selector,
		compose:            config.Compose,
		limits:             config.Limits,
		redactor:           NewSummaryRedactor(config.ConfiguredAPIKeys),
		requestBudget:      config.RequestBudget,
		observeTermination: config.ObserveTermination,
	}, nil
}

// Call is one selected model call. Its methods must be called from one
// goroutine.
type Call struct {
	modelID    string
	ctx        context.Context
	cancel     context.CancelFunc
	contextErr func() error
	model      provider.LanguageModel
	options    provider.CallOptions
	history    ToolHistory
	attempts   *attemptCapture
	limits     Limits
}

// Call rebuilds the prompt's tool history, applies host request policy and
// selects the model for a request. It fails inconsistent history with
// [ErrInvalidToolHistory] before anything else. It then refuses protected call
// headers with [ErrProtectedCallHeader], and removes the call-level
// [ControlNamespace] from options to pass it to the selector. The configured
// [ModelComposer] then composes the model the call invokes around the selected
// model; a composer that fails, panics or returns an invalid model fails the
// call as internal. The call counts as entered only when the selected model
// itself is invoked, so a composed layer that ends the call first records no
// attempt. A
// context that has ended before or during selection decides the outcome, and
// its error is returned. A translator set with [WithTranslator] reaches every
// physical attempt of this call only.
func (r *Runtime) Call(ctx context.Context, modelID string, options provider.CallOptions, callOptions ...CallOption) (*Call, error) {
	var config callConfig
	for _, apply := range callOptions {
		apply(&config)
	}
	history, err := RebuildToolHistory(options.Prompt)
	if err != nil {
		return nil, err
	}
	options, gateway, err := applyPolicy(options)
	if err != nil {
		return nil, err
	}
	cancel := func() {}
	if r.requestBudget > 0 {
		ctx, cancel = context.WithTimeoutCause(ctx, r.requestBudget, errRequestBudget)
	}
	contextErr := r.contextError(ctx)
	if err := contextErr(); err != nil {
		cancel()
		return nil, err
	}
	selected, attempts, err := r.selectModel(ctx, modelID, options, gateway)
	if ctxErr := contextErr(); ctxErr != nil {
		err = ctxErr
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return &Call{modelID: selected.ID, ctx: withTranslator(attempts.withObserver(ctx), config.translator), cancel: cancel, contextErr: contextErr, model: selected.Model, options: options, history: history, attempts: attempts, limits: r.limits}, nil
}

// Termination identifies why an inference execution context ended.
type Termination string

const (
	// TerminationBudget reports expiry of the Gateway's execution budget.
	TerminationBudget Termination = "budget_exhausted"
	// TerminationCanceled reports cancellation of the incoming context.
	TerminationCanceled Termination = "canceled"
	// TerminationDeadline reports expiry of the incoming context's deadline.
	TerminationDeadline Termination = "deadline_exceeded"
)

func (r *Runtime) contextError(ctx context.Context) func() error {
	observed := false
	return func() error {
		err := ctx.Err()
		if err != nil && !observed && r.observeTermination != nil {
			observed = true
			reason := TerminationCanceled
			if context.Cause(ctx) == errRequestBudget {
				reason = TerminationBudget
			} else if err == context.DeadlineExceeded {
				reason = TerminationDeadline
			}
			r.observeTermination(ctx, reason)
		}
		return err
	}
}

func (r *Runtime) selectModel(ctx context.Context, modelID string, options provider.CallOptions, gateway json.RawMessage) (selected Selection, attempts *attemptCapture, err error) {
	defer func() {
		if recover() != nil {
			selected, attempts, err = Selection{}, nil, errInternal
		}
	}()
	selected, err = r.selector(ctx, modelID, options, gateway)
	if err != nil {
		return selected, nil, err
	}
	if !validSelection(selected) {
		return Selection{}, nil, errInternal
	}
	attempts = newAttemptCapture(modelID, selected, r.redactor.With(selected.keys))
	selected.capture = attempts
	selected.Model = enteredModel{LanguageModel: selected.Model, attempts: attempts}
	if r.compose == nil {
		return selected, attempts, nil
	}
	selected.Model, err = r.compose(selected)
	if err != nil || !validSelection(selected) {
		return Selection{}, nil, errInternal
	}
	return selected, attempts, nil
}

// enteredModel records the call's entry when the selected model itself is
// invoked, beneath every composed layer.
type enteredModel struct {
	provider.LanguageModel
	attempts *attemptCapture
}

func (m enteredModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	m.attempts.enter()
	return m.LanguageModel.DoGenerate(ctx, options)
}

func (m enteredModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	m.attempts.enter()
	return m.LanguageModel.DoStream(ctx, options)
}

func validSelection(selected Selection) (valid bool) {
	defer func() {
		if recover() != nil {
			valid = false
		}
	}()
	return selected.ID != "" && utf8.ValidString(selected.ID) && !isNilInterface(selected.Model) && selected.Model.SpecificationVersion() == "v4"
}

// ModelID returns the logical model identity chosen by the selector.
func (c *Call) ModelID() string { return c.modelID }

// Generate invokes the model once. A panic or a missing result fails as
// internal, and a result returned after the context ended is discarded in
// favor of the context's error. A result that breaks an output lifecycle rule,
// checked with [ValidateGenerateResult] against the call's tool history, fails
// with [ErrInvalidOutput]. The model named by the result's last valid
// Anthropic server-side fallback marker becomes the selected attempt's served
// model, except for Foundry.
func (c *Call) Generate() (*provider.GenerateResult, error) {
	if err := c.contextErr(); err != nil {
		return nil, err
	}
	modelContext, cancel := context.WithCancel(c.ctx)
	defer cancel()
	result, err := c.generate(modelContext)
	if ctxErr := c.contextErr(); ctxErr != nil {
		c.attempts.discard()
		return nil, ctxErr
	}
	if err != nil {
		return result, err
	}
	c.attempts.serveContent(result.Content)
	if ValidateGenerateResult(result, c.history) != nil {
		return nil, ErrInvalidOutput
	}
	return result, nil
}

func (c *Call) generate(ctx context.Context) (result *provider.GenerateResult, err error) {
	defer func() {
		if recover() != nil {
			result, err = nil, errInternal
		}
		if result == nil && err == nil {
			err = errInternal
		}
	}()
	return c.model.DoGenerate(ctx, c.options)
}

// Stream invokes the model's stream once. A failed setup, or a stream returned
// after the context ended, is canceled and drained once. Validation is strict
// unless the adapter opts into [WithInterruptedBlocks] or [WithSupersededText].
func (c *Call) Stream(options ...StreamOption) (*Stream, error) {
	if err := c.contextErr(); err != nil {
		return nil, err
	}
	modelContext, cancel := context.WithCancel(withStreamOptions(c.ctx, options...))
	result, err := c.stream(modelContext)
	if ctxErr := c.contextErr(); ctxErr != nil {
		c.abandon(cancel, result)
		c.attempts.discard()
		return nil, ctxErr
	}
	if !isNilInterface(err) {
		c.abandon(cancel, result)
		return nil, err
	}
	if result == nil || result.Stream == nil {
		c.abandon(cancel, result)
		return nil, errInternal
	}
	return &Stream{
		attempts:   c.attempts,
		contextErr: c.contextErr,
		model:      modelContext,
		cancel:     cancel,
		parts:      result.Stream,
		idle:       time.NewTimer(c.limits.StreamIdleDuration),
		limits:     c.limits,
		validator:  NewStreamValidator(modelContext, c.history),
	}, nil
}

func (c *Call) stream(ctx context.Context) (result *provider.StreamResult, err error) {
	defer func() {
		if recover() != nil {
			result, err = nil, errInternal
		}
	}()
	return c.model.DoStream(ctx, c.options)
}

func (c *Call) abandon(cancel context.CancelFunc, result *provider.StreamResult) {
	cancel()
	if result != nil {
		StartDrain(result.Stream, c.limits.StreamDrainDuration)
	}
}

// View seals the call's attempt capture and projects it for an outcome that
// failed with err, or succeeded when err is nil, [ErrInvalidOutput] or an
// extension outcome after the selected model was entered.
func (c *Call) View(err error) View { return c.attempts.view(err) }

// Close seals the call's attempt capture.
func (c *Call) Close() {
	if c.cancel != nil {
		_ = c.contextErr()
		c.cancel()
		c.cancel = nil
	}
	c.attempts.discard()
}

// Wait is the outcome of waiting for a stream part.
type Wait uint8

const (
	WaitPart Wait = iota + 1
	WaitClosed
	WaitCanceled
	WaitDeadline
	WaitIdleTimeout
	// WaitInvalidOutput reports a part that broke an output lifecycle rule. The
	// part is not delivered.
	WaitInvalidOutput
	// WaitFinished reports that the provider closed the stream after a finish.
	// It is a terminal success, which adapters do not classify.
	WaitFinished
	// WaitClosedAfterError reports that the provider closed the stream after an
	// error part with no lifecycle part since. The error part already reported
	// the failure, so adapters end the stream without classifying the close.
	WaitClosedAfterError
)

// Err returns the error a terminal wait outcome stands for, and nil for
// WaitPart, WaitFinished and WaitClosedAfterError.
func (w Wait) Err() error {
	switch w {
	case WaitPart, WaitFinished, WaitClosedAfterError:
		return nil
	case WaitInvalidOutput:
		return ErrInvalidOutput
	case WaitCanceled:
		return context.Canceled
	case WaitDeadline, WaitIdleTimeout:
		return context.DeadlineExceeded
	default:
		return errInternal
	}
}

// Stream is an established model stream. Its methods must be called from one
// goroutine, and Close must be called once the adapter is done.
type Stream struct {
	attempts   *attemptCapture
	contextErr func() error
	model      context.Context
	cancel     context.CancelFunc
	parts      <-chan provider.StreamPart
	idle       *time.Timer
	limits     Limits
	validator  *StreamValidator
	terminal   Wait
	waited     bool
	closeAll   sync.Once
}

// Next waits for the next part and validates it with the call's
// [StreamValidator]. The idle duration restarts on each call after the first,
// so it measures the time since the previous part was handled. Every outcome
// other than [WaitPart] cancels the model context first.
//
// A part that breaks a lifecycle rule closes the stream and returns
// [WaitInvalidOutput] without the part. A provider close returns
// [WaitFinished] when the last lifecycle part was a finish,
// [WaitClosedAfterError] when an error part followed the last lifecycle part,
// and [WaitClosed] otherwise. Invalid output and finished are sticky: later
// calls return them again without reading. A delivered Anthropic server-side
// fallback marker updates the served model of the call's view, except for Foundry.
func (s *Stream) Next() (provider.StreamPart, Wait) {
	if s.terminal != 0 {
		return provider.StreamPart{}, s.terminal
	}
	if err := s.contextErr(); err != nil {
		return s.endForContext(err)
	}
	if s.waited {
		s.idle.Reset(s.limits.StreamIdleDuration)
	}
	s.waited = true
	for {
		select {
		case part, ok := <-s.parts:
			if err := s.contextErr(); err != nil {
				return s.endForContext(err)
			}
			if ok {
				if part.Type == provider.PartPing {
					continue
				}
				if s.validator.Check(part) != nil {
					s.Close()
					s.terminal = WaitInvalidOutput
					return provider.StreamPart{}, WaitInvalidOutput
				}
				if part.Type == provider.PartCustom {
					s.attempts.servePart(part.Kind, part.ProviderMetadata)
				}
				return part, WaitPart
			}
			s.cancel()
			if s.validator.SegmentFinished() {
				s.terminal = WaitFinished
				return provider.StreamPart{}, WaitFinished
			}
			if s.validator.TrailingError() {
				return provider.StreamPart{}, WaitClosedAfterError
			}
			return provider.StreamPart{}, WaitClosed
		case <-s.model.Done():
			return s.endForContext(s.contextErr())
		case <-s.idle.C:
			if err := s.contextErr(); err != nil {
				return s.endForContext(err)
			}
			s.cancel()
			return provider.StreamPart{}, WaitIdleTimeout
		}
	}
}

// LastPartAbandonedBlocks reports whether the last delivered finish abandoned open blocks.
func (s *Stream) LastPartAbandonedBlocks() bool {
	return s.validator.abandonedOpenBlocks
}

func (s *Stream) endForContext(err error) (provider.StreamPart, Wait) {
	s.cancel()
	if err == context.DeadlineExceeded {
		s.terminal = WaitDeadline
	} else {
		s.terminal = WaitCanceled
	}
	return provider.StreamPart{}, s.terminal
}

// Close cancels the model context and starts one drain, bounded by the drain
// duration. Later calls have no effect.
func (s *Stream) Close() {
	s.closeAll.Do(func() {
		s.cancel()
		s.idle.Stop()
		StartDrain(s.parts, s.limits.StreamDrainDuration)
	})
}

// StartDrain drains parts on its own goroutine until it closes or duration
// passes. A nil channel is not drained.
func StartDrain(parts <-chan provider.StreamPart, duration time.Duration) {
	if parts != nil {
		go drain(parts, duration)
	}
}

func drain(parts <-chan provider.StreamPart, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-parts:
			if !ok {
				return
			}
		case <-timer.C:
			return
		}
	}
}
