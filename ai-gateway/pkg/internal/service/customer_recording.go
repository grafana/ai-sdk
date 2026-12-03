package service

import (
	"context"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/middleware"
	agentmiddleware "github.com/grafana/ai-sdk/middleware/agentobservability"
	"github.com/grafana/ai-sdk/provider"
	"go.opentelemetry.io/otel/trace"
)

type recordingClientResolver func(context.Context, customertelemetry.Stack) *customertelemetry.Recording

func customerObserver(acquire recordingClientResolver, model provider.LanguageModel, label string, drain time.Duration) middleware.Middleware {
	if label == "" {
		label = boundedObservationValue(model.ModelID())
		if label == "" {
			label = "catalog"
		}
	}
	identity := middleware.Wrap(middleware.WrapOptions{Model: model, ProviderID: "gateway", ModelID: label})
	recording := func(ctx context.Context) (middleware.Middleware, bool) {
		caller, _ := auth.CallerFromContext(ctx)
		stack, err := customertelemetry.StackFromCaller(caller)
		if err != nil {
			return middleware.Middleware{}, false
		}
		record := acquire(ctx, stack)
		if record == nil {
			return middleware.Middleware{}, false
		}
		conversation := observationCorrelationID(ctx)
		return agentmiddleware.RecordingMiddleware(agentmiddleware.RecordingOptions{
			StreamDrainTimeout: drain,
			IdentitySource:     agentmiddleware.IdentityRequested,
			ContextSource:      agentmiddleware.ContextProvidedOnly,
			ClientResolver:     func(context.Context) *agento11y.Client { return record.Client },
			ContextProvider: func(context.Context) agentmiddleware.ContextInfo {
				return agentmiddleware.ContextInfo{ConversationID: conversation}
			},
			GenerationFilter: func(input agentmiddleware.GenerationFilterInput) agento11y.Generation {
				if input.Canceled {
					record.MarkCanceled()
				}
				return customerGeneration(input)
			},
			OnRecordComplete: record.Complete,
		}), true
	}
	return middleware.Middleware{
		WrapGenerate: func(ctx context.Context, p middleware.WrapGenerateParams) (*provider.GenerateResult, error) {
			observer, ok := recording(ctx)
			if !ok {
				return p.DoGenerate(ctx)
			}
			return observer.WrapGenerate(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapGenerateParams{
				Model: identity, DoGenerate: func(context.Context) (*provider.GenerateResult, error) { return p.DoGenerate(ctx) },
			})
		},
		WrapStream: func(ctx context.Context, p middleware.WrapStreamParams) (*provider.StreamResult, error) {
			observer, ok := recording(ctx)
			if !ok {
				return p.DoStream(ctx)
			}
			return observer.WrapStream(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapStreamParams{
				Model: identity, DoStream: func(context.Context) (*provider.StreamResult, error) { return p.DoStream(ctx) },
			})
		},
	}
}

func customerGeneration(input agentmiddleware.GenerationFilterInput) agento11y.Generation {
	g := input.Generation
	g.Usage.InputSemantics = agento11y.TokenInputSemanticsInclusive
	return agento11y.Generation{Model: g.Model, Usage: g.Usage, CompletedAt: g.CompletedAt, StopReason: unifiedAgentStopReason(input.FinishReason)}
}
