package service

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/agento11y/go/agento11y/testkit"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func TestCustomerObserver_LeaseLifetime(t *testing.T) {
	telemetry, err := NewTelemetry(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	env := testkit.NewEnv(t)
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, Remote: true})
	base := observedCallerContext(t, telemetry, auth.AccessModeCloud, "front-door", "user:u1")
	for _, tc := range []struct {
		name                 string
		stream, fail, cancel bool
	}{
		{name: "unary"}, {name: "unary failure", fail: true},
		{name: "stream EOF", stream: true}, {name: "stream setup failure", stream: true, fail: true},
		{name: "stream cancellation", stream: true, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(trace.ContextWithRemoteSpanContext(base, parent))
			defer cancel()
			var releases atomic.Int32
			done := make(chan struct{}, 2)
			acquire := func(_ context.Context, stack customertelemetry.Stack, countersOnly bool) *customertelemetry.Recording {
				assert.False(t, countersOnly)
				assert.Equal(t, testNamespace, stack.Namespace())
				return &customertelemetry.Recording{Client: env.Client, Complete: func() { releases.Add(1); done <- struct{}{} }}
			}
			failure := errors.New("provider-error-canary")
			parts := make(chan provider.StreamPart)
			result := &provider.GenerateResult{}
			model := &observabilityTestModel{
				generate: func(native context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
					assert.True(t, parent.Equal(trace.SpanContextFromContext(native)))
					assert.Equal(t, "value-canary", opts.Headers["original"])
					if tc.fail {
						return nil, failure
					}
					return result, nil
				},
				stream: func(native context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
					assert.True(t, parent.Equal(trace.SpanContextFromContext(native)))
					assert.Equal(t, "value-canary", opts.Headers["original"])
					if tc.fail {
						return nil, failure
					}
					return &provider.StreamResult{Stream: parts}, nil
				},
			}
			wrapped := middleware.Wrap(middleware.WrapOptions{Model: model, Middleware: []middleware.Middleware{customerObserver(acquire, execution.Selection{Model: model}, "byok", time.Second)}})
			opts := provider.CallOptions{Headers: map[string]string{"original": "value-canary"}}
			if tc.stream {
				stream, err := wrapped.DoStream(ctx, opts)
				if tc.fail {
					require.ErrorIs(t, err, failure)
				} else {
					require.NoError(t, err)
					if tc.cancel {
						cancel()
					} else {
						parts <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
						assert.Equal(t, provider.PartFinish, (<-stream.Stream).Type)
					}
					if !tc.cancel {
						assert.Zero(t, releases.Load(), "a finish part does not end ownership")
					}
					close(parts)
					for range stream.Stream {
					}
				}
			} else {
				got, err := wrapped.DoGenerate(ctx, opts)
				if tc.fail {
					require.ErrorIs(t, err, failure)
				} else {
					require.NoError(t, err)
					assert.Same(t, result, got)
				}
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("recording lease not released")
			}
			assert.EqualValues(t, 1, releases.Load())
		})
	}
}
