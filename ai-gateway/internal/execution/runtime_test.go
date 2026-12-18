package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testTimeout = time.Second

func testLimits() Limits {
	return Limits{StreamIdleDuration: testTimeout, StreamDrainDuration: testTimeout}
}

func directSelector(model provider.LanguageModel) RequestSelector {
	return func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
		return Selection{ID: id, Model: model}, nil
	}
}

func newRuntime(t *testing.T, selector RequestSelector, limits Limits) *Runtime {
	t.Helper()
	runtime, err := New(Config{Selector: selector, Limits: limits})
	require.NoError(t, err)
	return runtime
}

func newCall(t *testing.T, ctx context.Context, model provider.LanguageModel, limits Limits) *Call {
	t.Helper()
	call, err := newRuntime(t, directSelector(model), limits).Call(ctx, "request/model", provider.CallOptions{})
	require.NoError(t, err)
	t.Cleanup(call.Close)
	return call
}

type endingContext struct {
	name string
	ctx  func() context.Context
	err  error
	wait Wait
}

func endingContexts(t *testing.T) []endingContext {
	return []endingContext{
		{name: "deadline", err: context.DeadlineExceeded, wait: WaitDeadline, ctx: func() context.Context {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			t.Cleanup(cancel)
			return ctx
		}},
		{name: "canceled", err: context.Canceled, wait: WaitCanceled, ctx: func() context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(20*time.Millisecond, cancel)
			t.Cleanup(cancel)
			return ctx
		}},
	}
}

// readyProducer returns a stream that always has a part ready, and the number
// of parts taken from it so far.
func readyProducer(t *testing.T) (chan provider.StreamPart, *atomic.Int64) {
	parts := make(chan provider.StreamPart)
	var produced atomic.Int64
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case parts <- provider.StreamPart{Type: provider.PartRaw}:
				produced.Add(1)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-stopped
	})
	return parts, &produced
}

func TestNew_Validation(t *testing.T) {
	_, err := New(Config{Limits: testLimits()})
	assert.ErrorIs(t, err, errNilSelector)
	_, err = New(Config{Selector: directSelector(&generateModel{}), Limits: Limits{StreamDrainDuration: time.Second}})
	assert.ErrorIs(t, err, errIdleDuration)
	_, err = New(Config{Selector: directSelector(&generateModel{}), Limits: DefaultLimits})
	assert.NoError(t, err)
}

func TestRuntimeCall_Selection(t *testing.T) {
	var typedNil *generateModel
	for _, tc := range []struct {
		name     string
		selector RequestSelector
		err      error
	}{
		{name: "panic", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			panic("private")
		}, err: errInternal},
		{name: "empty id", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{Model: &generateModel{}}, nil
		}, err: errInternal},
		{name: "invalid id", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{ID: string([]byte{0xff}), Model: &generateModel{}}, nil
		}, err: errInternal},
		{name: "nil model", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{ID: "id"}, nil
		}, err: errInternal},
		{name: "typed nil model", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{ID: "id", Model: typedNil}, nil
		}, err: errInternal},
		{name: "selector error", selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{}, ErrInvalidBYOK
		}, err: ErrInvalidBYOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newRuntime(t, tc.selector, testLimits()).Call(t.Context(), "id", provider.CallOptions{})
			assert.ErrorIs(t, err, tc.err)
		})
	}

	t.Run("passes the gateway controls", func(t *testing.T) {
		var received json.RawMessage
		runtime := newRuntime(t, func(_ context.Context, id string, _ provider.CallOptions, gateway json.RawMessage) (Selection, error) {
			received = gateway
			return Selection{ID: id, Model: &generateModel{}}, nil
		}, testLimits())
		_, err := runtime.Call(t.Context(), "id", provider.CallOptions{ProviderOptions: provider.ProviderOptions{ControlNamespace: provider.RawProviderOption{Key: ControlNamespace, Raw: json.RawMessage(`{"byok":{}}`)}}})
		require.NoError(t, err)
		assert.JSONEq(t, `{"byok":{}}`, string(received))
	})

	t.Run("ended context does not select", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var selections atomic.Int32
		runtime := newRuntime(t, func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			selections.Add(1)
			return Selection{}, nil
		}, testLimits())
		_, err := runtime.Call(ctx, "id", provider.CallOptions{})
		assert.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, selections.Load())
	})

	for _, ending := range endingContexts(t) {
		t.Run("selection returns after "+ending.name, func(t *testing.T) {
			model := &generateModel{}
			runtime := newRuntime(t, func(ctx context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
				<-ctx.Done()
				return Selection{ID: id, Model: model}, nil
			}, testLimits())
			_, err := runtime.Call(ending.ctx(), "id", provider.CallOptions{})
			assert.ErrorIs(t, err, ending.err)
			assert.Zero(t, model.callCount())
		})
	}
}

func TestRuntimeCall_Compose(t *testing.T) {
	newComposed := func(t *testing.T, compose ModelComposer) (*Runtime, *generateModel) {
		t.Helper()
		selected := &generateModel{modelID: "selected"}
		runtime, err := New(Config{Selector: func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
			return ConfiguredSelection(id, selected, nil), nil
		}, Compose: compose, Limits: testLimits()})
		require.NoError(t, err)
		return runtime, selected
	}

	t.Run("call invokes the composed model", func(t *testing.T) {
		composed := &generateModel{modelID: "composed"}
		var received []Selection
		runtime, selected := newComposed(t, func(s Selection) (provider.LanguageModel, error) {
			received = append(received, s)
			return composed, nil
		})
		call, err := runtime.Call(t.Context(), "id", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		_, err = call.Generate()
		require.NoError(t, err)
		require.Len(t, received, 1)
		assert.Equal(t, "id", received[0].ID)
		assert.Equal(t, SourceOperatorCatalog, received[0].Source)
		entered, ok := received[0].Model.(enteredModel)
		require.True(t, ok)
		assert.Same(t, selected, entered.LanguageModel)
		assert.Equal(t, 1, composed.callCount())
		assert.Zero(t, selected.callCount())
	})

	var typedNil *generateModel
	for _, tc := range []struct {
		name    string
		compose ModelComposer
	}{
		{name: "error", compose: func(Selection) (provider.LanguageModel, error) { return nil, errors.New("private") }},
		{name: "panic", compose: func(Selection) (provider.LanguageModel, error) { panic("private") }},
		{name: "nil model", compose: func(Selection) (provider.LanguageModel, error) { return nil, nil }},
		{name: "typed nil model", compose: func(Selection) (provider.LanguageModel, error) { return typedNil, nil }},
	} {
		t.Run("composer "+tc.name+" fails as internal", func(t *testing.T) {
			runtime, selected := newComposed(t, tc.compose)
			_, err := runtime.Call(t.Context(), "id", provider.CallOptions{})
			assert.ErrorIs(t, err, errInternal)
			assert.Zero(t, selected.callCount())
		})
	}

	t.Run("a layer that refuses before the selected model records no attempt", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			runtime, selected := newComposedConfigured(t, func(Selection) (provider.LanguageModel, error) {
				return &generateModel{
					generate: func(context.Context) (*provider.GenerateResult, error) { return nil, extension.ErrDenied },
					stream:   func(context.Context) (*provider.StreamResult, error) { return nil, extension.ErrDenied },
				}, nil
			})
			call, err := runtime.Call(t.Context(), "id", provider.CallOptions{})
			require.NoError(t, err)
			if stream {
				_, err = call.Stream()
			} else {
				_, err = call.Generate()
			}
			assert.ErrorIs(t, err, extension.ErrDenied)
			assert.Nil(t, call.View(err).Overview)
			assert.Zero(t, selected.callCount())
			call.Close()
		}
	})

	t.Run("a layer that invokes the selected model records its attempt", func(t *testing.T) {
		runtime, selected := newComposedConfigured(t, func(s Selection) (provider.LanguageModel, error) {
			inner := s.Model
			return &generateModel{generate: func(ctx context.Context) (*provider.GenerateResult, error) {
				if _, err := inner.DoGenerate(ctx, provider.CallOptions{}); err != nil {
					return nil, err
				}
				return nil, extension.ErrDenied
			}}, nil
		})
		call, err := runtime.Call(t.Context(), "id", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		_, err = call.Generate()
		assert.ErrorIs(t, err, extension.ErrDenied)
		view := call.View(err)
		require.NotNil(t, view.Overview)
		require.Len(t, view.Overview.Attempts, 1)
		assert.Equal(t, fallback.AttemptSelected, view.Overview.Attempts[0].Outcome)
		assert.Equal(t, 1, selected.callCount())
	})

	t.Run("selection errors skip the composer", func(t *testing.T) {
		var composed atomic.Int32
		runtime, err := New(Config{Selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return Selection{}, ErrInvalidBYOK
		}, Compose: func(s Selection) (provider.LanguageModel, error) {
			composed.Add(1)
			return s.Model, nil
		}, Limits: testLimits()})
		require.NoError(t, err)
		_, err = runtime.Call(t.Context(), "id", provider.CallOptions{})
		assert.ErrorIs(t, err, ErrInvalidBYOK)
		assert.Zero(t, composed.Load())
	})
}

func TestCallGenerate(t *testing.T) {
	t.Run("result", func(t *testing.T) {
		result, err := newCall(t, t.Context(), &generateModel{}, testLimits()).Generate()
		require.NoError(t, err)
		assert.NotNil(t, result)
	})

	for _, tc := range []struct {
		name     string
		generate func(context.Context) (*provider.GenerateResult, error)
	}{
		{name: "panic", generate: func(context.Context) (*provider.GenerateResult, error) { panic("private") }},
		{name: "nil nil", generate: func(context.Context) (*provider.GenerateResult, error) { return nil, nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newCall(t, t.Context(), &generateModel{generate: tc.generate}, testLimits()).Generate()
			assert.ErrorIs(t, err, errInternal)
		})
	}

	for _, ending := range endingContexts(t) {
		t.Run("late result after "+ending.name+" is discarded", func(t *testing.T) {
			model := &generateModel{generate: func(ctx context.Context) (*provider.GenerateResult, error) {
				<-ctx.Done()
				return &provider.GenerateResult{FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
			}}
			call := newCall(t, ending.ctx(), model, testLimits())
			result, err := call.Generate()
			assert.Nil(t, result)
			assert.ErrorIs(t, err, ending.err)
		})
	}

	for name, selector := range map[string]func(provider.LanguageModel) RequestSelector{
		"configured": func(model provider.LanguageModel) RequestSelector {
			return CatalogSelector(staticResolver{resolved: catalog.ResolvedModel{ID: "canonical", Model: model, Candidates: []catalog.ConfiguredCandidate{{Provider: "native", ModelID: "A"}, {Provider: "native", ModelID: "B"}}}})
		},
		"request accounts": func(model provider.LanguageModel) RequestSelector {
			return func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
				return AccountSelection(id, model, accountAttempts("native", "A", 2)), nil
			}
		},
	} {
		t.Run("late fallback attempts are not projected/"+name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := &generateModel{modelID: "A", generate: func(context.Context) (*provider.GenerateResult, error) {
				cancel()
				return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "unowned late native failure"})
			}}
			second := &generateModel{modelID: "B"}
			model, err := fallback.New(first, second)
			require.NoError(t, err)
			call, err := newRuntime(t, selector(model), testLimits()).Call(ctx, "alias", provider.CallOptions{})
			require.NoError(t, err)
			_, err = call.Generate()
			require.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, call.View(err).Overview)
			assert.Zero(t, second.callCount())
		})
	}
}

func TestCallGenerate_CanceledAttemptIsNotPublished(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	first := &generateModel{modelID: "A", generate: func(ctx context.Context) (*provider.GenerateResult, error) {
		close(entered)
		<-ctx.Done()
		return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 401, Message: "handler-rejected native failure"})
	}}
	second := &generateModel{modelID: "B"}
	model, err := fallback.New(first, second)
	require.NoError(t, err)
	observations := make(chan fallback.Attempt, 1)
	model.WithAttemptObserver(func(_ context.Context, attempt fallback.Attempt) { observations <- attempt })
	resolved := catalog.ResolvedModel{ID: "canonical", Model: model, Candidates: []catalog.ConfiguredCandidate{{Provider: "native", ModelID: "A"}, {Provider: "native", ModelID: "B"}}}
	call, err := newRuntime(t, CatalogSelector(staticResolver{resolved: resolved}), testLimits()).Call(ctx, "alias", provider.CallOptions{})
	require.NoError(t, err)
	go func() { <-entered; cancel() }()
	_, err = call.Generate()
	require.ErrorIs(t, err, context.Canceled)
	attempt := <-observations
	assert.Equal(t, fallback.AttemptCanceled, attempt.Outcome)
	require.NotNil(t, attempt.SourceErr)
	assert.Contains(t, attempt.SourceErr.Error(), "handler-rejected native failure")
	assert.Nil(t, call.View(err).Overview)
	assert.Nil(t, call.View(nil).Overview)
	assert.Zero(t, second.callCount())
}

func TestDrain_DelayedClose(t *testing.T) {
	parts := make(chan provider.StreamPart)
	done := make(chan struct{})
	go func() {
		drain(parts, testTimeout)
		close(done)
	}()
	parts <- provider.StreamPart{Type: provider.PartRaw}
	close(parts)
	requireClosed(t, done, "drain did not observe delayed close")
}

func TestRuntime_ConcurrentCallsAreIsolated(t *testing.T) {
	failing := provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "first failed"})
	resolver := func(failFirst bool) catalog.ResolvedModel {
		first := &generateModel{modelID: "A", generate: func(context.Context) (*provider.GenerateResult, error) {
			time.Sleep(10 * time.Millisecond)
			if failFirst {
				return nil, failing
			}
			return &provider.GenerateResult{FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}
		model, err := fallback.New(first, &generateModel{modelID: "B"})
		require.NoError(t, err)
		return catalog.ResolvedModel{ID: "canonical", Model: model, Candidates: []catalog.ConfiguredCandidate{{Provider: "native", ModelID: "A"}, {Provider: "native", ModelID: "B"}}}
	}
	models := map[string]catalog.ResolvedModel{"fails": resolver(true), "succeeds": resolver(false)}
	runtime := newRuntime(t, func(ctx context.Context, id string, options provider.CallOptions, gateway json.RawMessage) (Selection, error) {
		return CatalogSelector(staticResolver{resolved: models[id]})(ctx, id, options, gateway)
	}, testLimits())
	var wg sync.WaitGroup
	overviews := make(map[string]*Overview)
	var mu sync.Mutex
	for range 8 {
		for id := range models {
			wg.Go(func() {
				call, err := runtime.Call(t.Context(), id, provider.CallOptions{})
				if !assert.NoError(t, err) {
					return
				}
				_, err = call.Generate()
				assert.NoError(t, err)
				mu.Lock()
				overviews[id] = call.View(nil).Overview
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	require.Len(t, overviews["fails"].Attempts, 2)
	assert.Equal(t, fallback.AttemptFailed, overviews["fails"].Attempts[0].Outcome)
	assert.Equal(t, fallback.AttemptSelected, overviews["fails"].Attempts[1].Outcome)
	require.Len(t, overviews["succeeds"].Attempts, 1)
	assert.Equal(t, fallback.AttemptSelected, overviews["succeeds"].Attempts[0].Outcome)
}

type accountKey struct{}

func TestRuntime_ConcurrentAccountCallsAreIsolated(t *testing.T) {
	first := &generateModel{modelID: "model", generate: func(ctx context.Context) (*provider.GenerateResult, error) {
		key := ctx.Value(accountKey{}).(string)
		time.Sleep(time.Millisecond)
		if strings.HasPrefix(key, "fails") {
			return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "rejected " + key, IsRetryable: new(true)})
		}
		return &provider.GenerateResult{FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	}}
	second := &generateModel{modelID: "model"}
	shared, err := fallback.New(first, second)
	require.NoError(t, err)
	runtime := newRuntime(t, func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
		return AccountSelection(id, shared, accountAttempts("native", "model", 2)), nil
	}, testLimits())
	const calls = 32
	views := make([]View, calls)
	keys := make([]string, calls)
	var wg sync.WaitGroup
	for i := range calls {
		keys[i] = fmt.Sprintf("succeeds-%d", i)
		if i%2 == 0 {
			keys[i] = fmt.Sprintf("fails-%d", i)
		}
		wg.Go(func() {
			call, err := runtime.Call(context.WithValue(t.Context(), accountKey{}, keys[i]), "native/model", provider.CallOptions{})
			if !assert.NoError(t, err) {
				return
			}
			_, err = call.Generate()
			assert.NoError(t, err)
			views[i] = call.View(nil)
			call.attempts.observe(t.Context(), fallback.Attempt{Index: 1, Provider: "native", ModelID: "model", Outcome: fallback.AttemptSelected})
			assert.Nil(t, call.View(nil).Overview, "late attempt after sealing")
		})
	}
	wg.Wait()
	for i, view := range views {
		require.NotNil(t, view.Overview, keys[i])
		if i%2 == 0 {
			require.Len(t, view.Overview.Attempts, 2)
			assert.Equal(t, fallback.AttemptFailed, view.Overview.Attempts[0].Outcome)
			assert.Equal(t, "rejected "+keys[i], view.Overview.Attempts[0].Error.Message)
			assert.Equal(t, fallback.AttemptSelected, view.Overview.Attempts[1].Outcome)
		} else {
			require.Len(t, view.Overview.Attempts, 1)
			assert.Equal(t, fallback.AttemptSelected, view.Overview.Attempts[0].Outcome)
		}
	}
	assert.Equal(t, calls, first.callCount())
	assert.Equal(t, calls/2, second.callCount())
}

type drainProbe struct {
	parts    chan provider.StreamPart
	drained  chan struct{}
	canceled chan struct{}
}

func newDrainProbe() *drainProbe {
	probe := &drainProbe{parts: make(chan provider.StreamPart), drained: make(chan struct{}), canceled: make(chan struct{})}
	go func() {
		probe.parts <- provider.StreamPart{Type: provider.PartRaw}
		close(probe.drained)
		close(probe.parts)
	}()
	return probe
}

func (p *drainProbe) watch(ctx context.Context) {
	go func() { <-ctx.Done(); close(p.canceled) }()
}

func requireClosed(t *testing.T, ch <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testTimeout):
		require.FailNow(t, message)
	}
}

func TestCallStream_Setup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream func(context.Context) (*provider.StreamResult, error)
		err    error
	}{
		{name: "panic", stream: func(context.Context) (*provider.StreamResult, error) { panic("private") }, err: errInternal},
		{name: "nil nil", stream: func(context.Context) (*provider.StreamResult, error) { return nil, nil }, err: errInternal},
		{name: "nil channel", stream: func(context.Context) (*provider.StreamResult, error) { return &provider.StreamResult{}, nil }, err: errInternal},
		{name: "error", stream: func(context.Context) (*provider.StreamResult, error) { return nil, ErrInvalidBYOK }, err: ErrInvalidBYOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newCall(t, t.Context(), &generateModel{stream: tc.stream}, testLimits()).Stream()
			assert.ErrorIs(t, err, tc.err)
		})
	}

	t.Run("errored stream is canceled and drained", func(t *testing.T) {
		probe := newDrainProbe()
		call := newCall(t, t.Context(), &generateModel{stream: func(ctx context.Context) (*provider.StreamResult, error) {
			probe.watch(ctx)
			return &provider.StreamResult{Stream: probe.parts}, errors.New("private")
		}}, testLimits())
		start := time.Now()
		_, err := call.Stream()
		require.Error(t, err)
		assert.Less(t, time.Since(start), testTimeout/2)
		requireClosed(t, probe.canceled, "model context was not canceled")
		requireClosed(t, probe.drained, "errored stream was not drained")
	})

	for _, ending := range endingContexts(t) {
		t.Run("late stream after "+ending.name+" is drained", func(t *testing.T) {
			probe := newDrainProbe()
			call := newCall(t, ending.ctx(), &generateModel{stream: func(ctx context.Context) (*provider.StreamResult, error) {
				<-ctx.Done()
				return &provider.StreamResult{Stream: probe.parts}, nil
			}}, testLimits())
			_, err := call.Stream()
			assert.ErrorIs(t, err, ending.err)
			requireClosed(t, probe.drained, "late stream was not drained")
		})
	}
}

func establish(t *testing.T, ctx context.Context, parts <-chan provider.StreamPart, limits Limits) (*Stream, func() context.Context) {
	t.Helper()
	var modelContext atomic.Value
	call := newCall(t, ctx, &generateModel{stream: func(ctx context.Context) (*provider.StreamResult, error) {
		modelContext.Store(ctx)
		return &provider.StreamResult{Stream: parts}, nil
	}}, limits)
	stream, err := call.Stream()
	require.NoError(t, err)
	t.Cleanup(stream.Close)
	return stream, func() context.Context { return modelContext.Load().(context.Context) }
}

func TestStreamNext_Outcomes(t *testing.T) {
	t.Run("part then closed", func(t *testing.T) {
		parts := make(chan provider.StreamPart, 1)
		parts <- provider.StreamPart{Type: provider.PartRaw}
		close(parts)
		stream, model := establish(t, t.Context(), parts, testLimits())
		part, wait := stream.Next()
		assert.Equal(t, WaitPart, wait)
		assert.Equal(t, provider.PartRaw, part.Type)
		assert.NoError(t, model().Err())
		_, wait = stream.Next()
		assert.Equal(t, WaitClosed, wait)
		assert.Error(t, model().Err())
	})

	for _, ending := range endingContexts(t) {
		t.Run(ending.name, func(t *testing.T) {
			stream, model := establish(t, ending.ctx(), make(chan provider.StreamPart), testLimits())
			_, wait := stream.Next()
			assert.Equal(t, ending.wait, wait)
			assert.Error(t, model().Err())
			assert.ErrorIs(t, wait.Err(), ending.err)
		})
	}

	t.Run("idle timeout", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 20 * time.Millisecond
		stream, model := establish(t, t.Context(), make(chan provider.StreamPart), limits)
		_, wait := stream.Next()
		assert.Equal(t, WaitIdleTimeout, wait)
		assert.Error(t, model().Err())
		assert.ErrorIs(t, wait.Err(), context.DeadlineExceeded)
	})

	t.Run("idle includes time before the first wait", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 20 * time.Millisecond
		parts := make(chan provider.StreamPart, 1)
		stream, _ := establish(t, t.Context(), parts, limits)
		time.Sleep(50 * time.Millisecond)
		_, wait := stream.Next()
		assert.Equal(t, WaitIdleTimeout, wait)
	})

	t.Run("activity resets idle time", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 100 * time.Millisecond
		parts := make(chan provider.StreamPart)
		go func() {
			defer close(parts)
			for range 6 {
				time.Sleep(50 * time.Millisecond)
				parts <- provider.StreamPart{Type: provider.PartRaw}
			}
		}()
		stream, _ := establish(t, t.Context(), parts, limits)
		for range 6 {
			_, wait := stream.Next()
			require.Equal(t, WaitPart, wait)
		}
		_, wait := stream.Next()
		assert.Equal(t, WaitClosed, wait)
	})
}

func TestStreamClose_Drain(t *testing.T) {
	t.Run("provider closes within the drain", func(t *testing.T) {
		parts := make(chan provider.StreamPart, 10)
		for range 10 {
			parts <- provider.StreamPart{Type: provider.PartRaw}
		}
		close(parts)
		stream, model := establish(t, t.Context(), parts, testLimits())
		stream.Close()
		assert.Error(t, model().Err())
		assert.Eventually(t, func() bool { return len(parts) == 0 }, testTimeout, time.Millisecond)
	})

	t.Run("permanently ready stream stops at the drain duration", func(t *testing.T) {
		limits := testLimits()
		limits.StreamDrainDuration = 25 * time.Millisecond
		parts, produced := readyProducer(t)
		stream, _ := establish(t, t.Context(), parts, limits)
		stream.Close()
		require.Eventually(t, func() bool { return produced.Load() > 0 }, testTimeout, time.Millisecond)
		time.Sleep(4 * limits.StreamDrainDuration)
		settled := produced.Load()
		time.Sleep(4 * limits.StreamDrainDuration)
		assert.Equal(t, settled, produced.Load())
	})

	t.Run("repeated close starts no second drain", func(t *testing.T) {
		limits := testLimits()
		limits.StreamDrainDuration = 25 * time.Millisecond
		parts, produced := readyProducer(t)
		stream, _ := establish(t, t.Context(), parts, limits)
		stream.Close()
		time.Sleep(4 * limits.StreamDrainDuration)
		settled := produced.Load()
		stream.Close()
		time.Sleep(4 * limits.StreamDrainDuration)
		assert.Equal(t, settled, produced.Load())
	})
}

func TestCall_ModelID(t *testing.T) {
	runtime := newRuntime(t, func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
		return Selection{ID: "canonical", Model: &generateModel{}}, nil
	}, testLimits())
	call, err := runtime.Call(t.Context(), "alias", provider.CallOptions{})
	require.NoError(t, err)
	defer call.Close()
	assert.Equal(t, "canonical", call.ModelID())
	assert.Nil(t, call.View(nil).Overview)
}

// invalidThenReady returns a stream that sends one invalid part and then
// always has a raw part ready, and the number of raw parts taken so far.
func invalidThenReady(t *testing.T) (chan provider.StreamPart, *atomic.Int64) {
	parts := make(chan provider.StreamPart)
	var produced atomic.Int64
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case parts <- provider.StreamPart{Type: provider.PartTextDelta, ID: "inactive"}:
		case <-stop:
			return
		}
		for {
			select {
			case parts <- provider.StreamPart{Type: provider.PartRaw}:
				produced.Add(1)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-stopped
	})
	return parts, &produced
}

func closedStream(parts ...provider.StreamPart) chan provider.StreamPart {
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return stream
}

// drainParts waits until Next returns something other than a part, and
// returns the delivered part types and that outcome.
func drainParts(t *testing.T, stream *Stream) ([]provider.StreamPartType, Wait) {
	t.Helper()
	var types []provider.StreamPartType
	for {
		part, wait := stream.Next()
		if wait != WaitPart {
			return types, wait
		}
		types = append(types, part.Type)
	}
}

func TestStreamNext_Validation(t *testing.T) {
	t.Run("invalid output cancels and drains once", func(t *testing.T) {
		limits := testLimits()
		limits.StreamDrainDuration = 25 * time.Millisecond
		parts, produced := invalidThenReady(t)
		stream, model := establish(t, t.Context(), parts, limits)
		part, wait := stream.Next()
		assert.Equal(t, WaitInvalidOutput, wait)
		assert.Equal(t, provider.StreamPart{}, part)
		assert.ErrorIs(t, wait.Err(), ErrInvalidOutput)
		assert.Error(t, model().Err())
		require.Eventually(t, func() bool { return produced.Load() > 0 }, testTimeout, time.Millisecond)
		time.Sleep(4 * limits.StreamDrainDuration)
		settled := produced.Load()
		_, wait = stream.Next()
		assert.Equal(t, WaitInvalidOutput, wait, "invalid output is sticky")
		stream.Close()
		time.Sleep(4 * limits.StreamDrainDuration)
		assert.Equal(t, settled, produced.Load(), "no wait or close reads again")
	})

	t.Run("pass-through parts consume the start position", func(t *testing.T) {
		stream, _ := establish(t, t.Context(), closedStream(provider.StreamPart{Type: provider.PartRaw}, provider.StreamPart{Type: provider.PartError}, provider.StreamPart{Type: provider.PartStreamStart}), testLimits())
		types, wait := drainParts(t, stream)
		assert.Equal(t, []provider.StreamPartType{provider.PartRaw, provider.PartError}, types)
		assert.Equal(t, WaitInvalidOutput, wait)
	})

	t.Run("pings are invisible to adapters and lifecycle validation", func(t *testing.T) {
		ping := provider.StreamPart{Type: provider.PartPing}
		stream, _ := establish(t, t.Context(), closedStream(ping, provider.StreamPart{Type: provider.PartStreamStart}, ping, validFinish(), ping), testLimits())
		types, wait := drainParts(t, stream)
		assert.Equal(t, []provider.StreamPartType{provider.PartStreamStart, provider.PartFinish}, types)
		assert.Equal(t, WaitFinished, wait)
	})

	t.Run("pings do not restart the idle wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			parts := make(chan provider.StreamPart, 1)
			stream, _ := establish(t, t.Context(), parts, testLimits())
			defer close(parts)
			done := make(chan Wait, 1)
			go func() {
				_, wait := stream.Next()
				done <- wait
			}()
			synctest.Wait()
			for range 3 {
				time.Sleep(testTimeout / 4)
				parts <- provider.StreamPart{Type: provider.PartPing}
				synctest.Wait()
			}
			time.Sleep(testTimeout / 4)
			synctest.Wait()
			select {
			case wait := <-done:
				assert.Equal(t, WaitIdleTimeout, wait)
			default:
				t.Error("pings extended the Gateway idle wait")
			}
		})
	})

	t.Run("close after finish is finished", func(t *testing.T) {
		stream, model := establish(t, t.Context(), closedStream(provider.StreamPart{Type: provider.PartResponseMeta}, validFinish(), provider.StreamPart{Type: provider.PartRaw}, provider.StreamPart{Type: provider.PartError}), testLimits())
		types, wait := drainParts(t, stream)
		assert.Equal(t, []provider.StreamPartType{provider.PartResponseMeta, provider.PartFinish, provider.PartRaw, provider.PartError}, types)
		assert.Equal(t, WaitFinished, wait)
		assert.NoError(t, wait.Err())
		assert.Error(t, model().Err())
		_, wait = stream.Next()
		assert.Equal(t, WaitFinished, wait)
	})

	t.Run("later segments are delivered", func(t *testing.T) {
		segment := []provider.StreamPart{{Type: provider.PartResponseMeta}, {Type: provider.PartTextStart, ID: "0"}, {Type: provider.PartTextEnd, ID: "0"}, validFinish()}
		stream, _ := establish(t, t.Context(), closedStream(append(append([]provider.StreamPart{}, segment...), segment...)...), testLimits())
		types, wait := drainParts(t, stream)
		assert.Len(t, types, 2*len(segment))
		assert.Equal(t, WaitFinished, wait)
	})

	for name, parts := range map[string][]provider.StreamPart{
		"close before any finish":           {{Type: provider.PartTextStart, ID: "t"}, {Type: provider.PartTextEnd, ID: "t"}},
		"close after a later metadata":      {validFinish(), {Type: provider.PartResponseMeta}},
		"close with only raw parts":         {{Type: provider.PartRaw}},
		"close after content past an error": {{Type: provider.PartError}, {Type: provider.PartTextStart, ID: "t"}},
	} {
		t.Run(name+" is closed", func(t *testing.T) {
			stream, _ := establish(t, t.Context(), closedStream(parts...), testLimits())
			_, wait := drainParts(t, stream)
			assert.Equal(t, WaitClosed, wait)
		})
	}

	for name, parts := range map[string][]provider.StreamPart{
		"close right after an error":            {{Type: provider.PartTextStart, ID: "t"}, {Type: provider.PartError}},
		"close after an error and raw parts":    {{Type: provider.PartRaw}, {Type: provider.PartError}, {Type: provider.PartRaw}},
		"close after an error in a new segment": {validFinish(), {Type: provider.PartResponseMeta}, {Type: provider.PartError}},
	} {
		t.Run(name+" is closed after an error", func(t *testing.T) {
			stream, model := establish(t, t.Context(), closedStream(parts...), testLimits())
			_, wait := drainParts(t, stream)
			assert.Equal(t, WaitClosedAfterError, wait)
			assert.NoError(t, wait.Err())
			assert.Error(t, model().Err())
		})
	}

	t.Run("idle time after finish keeps its outcome", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 20 * time.Millisecond
		parts := make(chan provider.StreamPart, 1)
		parts <- validFinish()
		stream, _ := establish(t, t.Context(), parts, limits)
		_, wait := stream.Next()
		require.Equal(t, WaitPart, wait)
		_, wait = stream.Next()
		assert.Equal(t, WaitIdleTimeout, wait)
	})

	for _, ending := range endingContexts(t) {
		t.Run(ending.name+" after finish keeps its outcome", func(t *testing.T) {
			parts := make(chan provider.StreamPart, 1)
			parts <- validFinish()
			stream, _ := establish(t, ending.ctx(), parts, testLimits())
			_, wait := stream.Next()
			require.Equal(t, WaitPart, wait)
			_, wait = stream.Next()
			assert.Equal(t, ending.wait, wait)
		})
	}

	t.Run("history seeds the stream", func(t *testing.T) {
		parts := closedStream(toolResult("hosted", "search", `{}`), validFinish())
		model := &generateModel{stream: func(context.Context) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: parts}, nil
		}}
		prompt := []provider.Message{provider.NewAssistantMessage(historyCall("hosted", "search", true))}
		call, err := newRuntime(t, directSelector(model), testLimits()).Call(t.Context(), "id", provider.CallOptions{Prompt: prompt})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		stream, err := call.Stream()
		require.NoError(t, err)
		t.Cleanup(stream.Close)
		types, wait := drainParts(t, stream)
		assert.Equal(t, []provider.StreamPartType{provider.PartToolResult, provider.PartFinish}, types)
		assert.Equal(t, WaitFinished, wait)
	})
}

func TestWait_Err(t *testing.T) {
	assert.NoError(t, WaitPart.Err())
	assert.NoError(t, WaitFinished.Err())
	assert.NoError(t, WaitClosedAfterError.Err())
	assert.ErrorIs(t, WaitInvalidOutput.Err(), ErrInvalidOutput)
	assert.Equal(t, CategoryInternal, ClassifyProvider(WaitInvalidOutput.Err()))
}

func newComposedConfigured(t *testing.T, compose ModelComposer) (*Runtime, *generateModel) {
	t.Helper()
	selected := &generateModel{modelID: "selected"}
	expected := []ExpectedAttempt{{ModelID: "id", CanonicalID: "canonical", Destination: catalog.ConfiguredCandidate{Provider: "native", ModelID: "backend"}}}
	runtime, err := New(Config{Selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
		return ConfiguredSelection("canonical", selected, expected), nil
	}, Compose: compose, Limits: testLimits()})
	require.NoError(t, err)
	return runtime, selected
}

// composedRuntime returns a runtime over selector whose composer hands each
// call's selection to the returned channel and invokes its model unchanged.
func composedRuntime(t *testing.T, selector RequestSelector) (*Runtime, <-chan Selection) {
	t.Helper()
	composed := make(chan Selection, 1)
	runtime, err := New(Config{Selector: selector, Compose: func(s Selection) (provider.LanguageModel, error) {
		composed <- s
		return s.Model, nil
	}, Limits: testLimits()})
	require.NoError(t, err)
	return runtime, composed
}

func TestRuntimeCall_ComposerCallFacts(t *testing.T) {
	unavailable := provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "overloaded", IsRetryable: new(true)})
	expected := configuredAttempts("alias", "canonical",
		catalog.ConfiguredCandidate{ProviderInstance: "primary", Provider: "native", ModelID: "A"},
		catalog.ConfiguredCandidate{ProviderInstance: "secondary", Provider: "native", ModelID: "B"},
	)
	composeFallback := func(t *testing.T, second *generateModel) (*Runtime, <-chan Selection) {
		t.Helper()
		first := &generateModel{modelID: "A",
			generate: func(context.Context) (*provider.GenerateResult, error) { return nil, unavailable },
			stream:   func(context.Context) (*provider.StreamResult, error) { return nil, unavailable },
		}
		model, err := fallback.New(first, second)
		require.NoError(t, err)
		return composedRuntime(t, func(context.Context, string, provider.CallOptions, json.RawMessage) (Selection, error) {
			return ConfiguredSelection("canonical", model, expected), nil
		})
	}
	outcomes := func(attempts []Attempt) []fallback.AttemptOutcome {
		var got []fallback.AttemptOutcome
		for _, attempt := range attempts {
			got = append(got, attempt.Outcome)
		}
		return got
	}
	failedThenSelected := []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected}

	t.Run("configured selection facts and unary attempts", func(t *testing.T) {
		runtime, composed := composeFallback(t, &generateModel{modelID: "B"})
		call, err := runtime.Call(t.Context(), "alias", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		selected := <-composed
		assert.Equal(t, "alias", selected.RequestedID())
		assert.Equal(t, "canonical", selected.CanonicalID())
		assert.Equal(t, expected, selected.Expected())
		selected.Expected()[0].ModelID = "mutated"
		assert.Equal(t, expected, selected.Expected())
		assert.Nil(t, selected.Attempts(nil), "before entry")

		_, err = call.Generate()
		require.NoError(t, err)
		read := selected.Attempts(nil)
		assert.Equal(t, failedThenSelected, outcomes(read))
		require.NotNil(t, read[0].Error)
		assert.Equal(t, 503, read[0].Error.StatusCode)
		assert.Equal(t, "secondary", read[1].ProviderInstance)
		view := call.View(nil)
		require.NotNil(t, view.Overview)
		assert.Equal(t, read, view.Overview.Attempts)
		assert.Nil(t, call.View(nil).Overview, "the read does not consume the view")
	})

	t.Run("stream attempts after the adapter sealed at the first part", func(t *testing.T) {
		parts := make(chan provider.StreamPart)
		runtime, composed := composeFallback(t, &generateModel{modelID: "B", stream: func(context.Context) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: parts}, nil
		}})
		call, err := runtime.Call(t.Context(), "alias", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		selected := <-composed
		streamed := make(chan *Stream, 1)
		go func() {
			stream, err := call.Stream()
			assert.NoError(t, err)
			streamed <- stream
		}()
		parts <- provider.StreamPart{Type: provider.PartStreamStart}
		stream := <-streamed
		t.Cleanup(stream.Close)
		_, wait := stream.Next()
		require.Equal(t, WaitPart, wait)
		view := call.View(wait.Err())
		require.NotNil(t, view.Overview)
		assert.Equal(t, failedThenSelected, outcomes(view.Overview.Attempts))
		assert.Equal(t, failedThenSelected, outcomes(selected.Attempts(nil)), "held open after the view")
		close(parts)
		_, wait = stream.Next()
		require.Equal(t, WaitClosed, wait)
		assert.Equal(t, view.Overview.Attempts, selected.Attempts(nil), "at stream end")
	})

	t.Run("account selection", func(t *testing.T) {
		runtime, composed := composedRuntime(t, func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
			return AccountSelection(id, &generateModel{modelID: "model"}, accountAttempts("native", "model", 1)), nil
		})
		call, err := runtime.Call(t.Context(), "native/model", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		selected := <-composed
		assert.Equal(t, "native/model", selected.RequestedID())
		assert.Empty(t, selected.CanonicalID())
		assert.Equal(t, accountAttempts("native", "model", 1), selected.Expected())
	})

	t.Run("selection without attribution", func(t *testing.T) {
		runtime, composed := composedRuntime(t, directSelector(&generateModel{modelID: "model"}))
		call, err := runtime.Call(t.Context(), "request/model", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		_, err = call.Generate()
		require.NoError(t, err)
		assert.Nil(t, (<-composed).Attempts(nil))
	})

	t.Run("selection outside a composer", func(t *testing.T) {
		selected := ConfiguredSelection("canonical", &generateModel{}, expected)
		assert.Empty(t, selected.RequestedID())
		assert.Nil(t, selected.Attempts(nil))
	})
}

func TestRuntime_StackCatalogKeysAreRedactedPerCall(t *testing.T) {
	echo := provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "catalog-key unused-key server-key", IsRetryable: new(true)})
	first := &generateModel{
		modelID:  "A",
		generate: func(context.Context) (*provider.GenerateResult, error) { return nil, echo },
		stream:   func(context.Context) (*provider.StreamResult, error) { return nil, echo },
	}
	second := &generateModel{modelID: "B", stream: func(context.Context) (*provider.StreamResult, error) {
		parts := make(chan provider.StreamPart, 1)
		parts <- provider.StreamPart{Type: provider.PartRaw}
		close(parts)
		return &provider.StreamResult{Stream: parts}, nil
	}}
	model, err := fallback.New(first, second)
	require.NoError(t, err)
	expected := []ExpectedAttempt{
		{ModelID: "stack", CanonicalID: "stack", Destination: catalog.ConfiguredCandidate{ProviderInstance: "primary", Provider: "native", ModelID: "A"}},
		{ModelID: "stack", CanonicalID: "stack", Destination: catalog.ConfiguredCandidate{ProviderInstance: "secondary", Provider: "native", ModelID: "B"}},
	}
	runtime, err := New(Config{Limits: testLimits(), ConfiguredAPIKeys: []string{"server-key"}, Selector: func(_ context.Context, id string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
		if id == "stack" {
			return StackCatalogSelection(id, "team", model, expected, []string{"catalog-key", "unused-key"}), nil
		}
		return AccountSelection(id, model, accountAttempts("native", "A", 1)), nil
	}})
	require.NoError(t, err)

	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming=%t", streaming), func(t *testing.T) {
			call, err := runtime.Call(t.Context(), "stack", provider.CallOptions{})
			require.NoError(t, err)
			if streaming {
				stream, err := call.Stream()
				require.NoError(t, err)
				_, wait := stream.Next()
				require.Equal(t, WaitPart, wait)
				stream.Close()
			} else {
				_, err = call.Generate()
				require.NoError(t, err)
			}
			view := call.View(nil)
			require.NotNil(t, view.Overview)
			require.Len(t, view.Overview.Attempts, 2)
			assert.Equal(t, "[REDACTED] [REDACTED] [REDACTED]", view.Overview.Attempts[0].Error.Message)
			assert.Equal(t, "[REDACTED] [REDACTED] [REDACTED]", view.Current(echo).Message)
		})
	}
	t.Run("later call keeps its own policy", func(t *testing.T) {
		call, err := runtime.Call(t.Context(), "native/model", provider.CallOptions{})
		require.NoError(t, err)
		t.Cleanup(call.Close)
		assert.Equal(t, "catalog-key unused-key [REDACTED]", call.View(nil).Current(echo).Message)
	})
}
