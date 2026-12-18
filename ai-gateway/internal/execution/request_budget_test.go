package execution

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestBudget(t *testing.T) {
	t.Run("selection and all attempts share the original deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const budget = time.Second
			wantDeadline := time.Now().Add(budget)
			verifyDeadline := func(ctx context.Context) {
				deadline, ok := ctx.Deadline()
				assert.True(t, ok)
				assert.Equal(t, wantDeadline, deadline)
			}
			first := &generateModel{modelID: "first", generate: func(ctx context.Context) (*provider.GenerateResult, error) {
				verifyDeadline(ctx)
				time.Sleep(budget / 4)
				return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503})
			}}
			second := &generateModel{modelID: "second", generate: func(ctx context.Context) (*provider.GenerateResult, error) {
				verifyDeadline(ctx)
				<-ctx.Done()
				return nil, ctx.Err()
			}}
			third := &generateModel{modelID: "third"}
			model, err := fallback.New(first, second, third)
			require.NoError(t, err)
			var observed []Termination
			runtime, err := New(Config{
				Selector: func(ctx context.Context, _ string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
					verifyDeadline(ctx)
					time.Sleep(budget / 4)
					return Selection{ID: "logical", Model: model}, nil
				},
				Limits: DefaultLimits, RequestBudget: budget,
				ObserveTermination: func(_ context.Context, reason Termination) { observed = append(observed, reason) },
			})
			require.NoError(t, err)
			call, err := runtime.Call(t.Context(), "logical", provider.CallOptions{})
			require.NoError(t, err)
			defer call.Close()
			_, err = call.Generate()
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Equal(t, wantDeadline, time.Now())
			assert.Equal(t, 1, first.callCount())
			assert.Equal(t, 1, second.callCount())
			assert.Zero(t, third.callCount())
			assert.Equal(t, []Termination{TerminationBudget}, observed)
		})
	})

	for _, tc := range []struct {
		name   string
		reason Termination
		err    error
	}{
		{"budget", TerminationBudget, context.DeadlineExceeded},
		{"earlier parent deadline", TerminationDeadline, context.DeadlineExceeded},
		{"caller cancellation", TerminationCanceled, context.Canceled},
	} {
		t.Run(tc.name+" during selection", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const budget = time.Second
				ctx := t.Context()
				endsAt := time.Now().Add(budget)
				switch tc.reason {
				case TerminationDeadline:
					var cancel context.CancelFunc
					endsAt = time.Now().Add(budget / 2)
					ctx, cancel = context.WithDeadline(ctx, endsAt)
					defer cancel()
				case TerminationCanceled:
					var cancel context.CancelFunc
					endsAt = time.Now().Add(budget / 2)
					ctx, cancel = context.WithCancel(ctx)
					defer cancel()
					time.AfterFunc(budget/2, cancel)
				}
				var observed []Termination
				runtime, err := New(Config{
					Selector: func(ctx context.Context, _ string, _ provider.CallOptions, _ json.RawMessage) (Selection, error) {
						<-ctx.Done()
						return Selection{}, ctx.Err()
					},
					Limits: DefaultLimits, RequestBudget: budget,
					ObserveTermination: func(_ context.Context, reason Termination) { observed = append(observed, reason) },
				})
				require.NoError(t, err)
				call, err := runtime.Call(ctx, "logical", provider.CallOptions{})
				assert.Nil(t, call)
				assert.ErrorIs(t, err, tc.err)
				assert.Equal(t, []Termination{tc.reason}, observed)
				assert.Equal(t, endsAt, time.Now())
			})
		})
	}
}
