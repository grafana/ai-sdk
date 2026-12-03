package service

import (
	"context"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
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

func customerObserver(acquire recordingClientResolver, selected execution.Selection, label string, drain time.Duration) middleware.Middleware {
	model := selected.Model
	if label == "" {
		label = boundedObservationValue(model.ModelID())
		if label == "" {
			label = "catalog"
		}
	}
	identity := middleware.Wrap(middleware.WrapOptions{Model: model, ProviderID: "gateway", ModelID: label})
	recording := func(ctx context.Context) (middleware.Middleware, *customertelemetry.Recording) {
		caller, _ := auth.CallerFromContext(ctx)
		stack, err := customertelemetry.StackFromCaller(caller)
		if err != nil {
			return middleware.Middleware{}, nil
		}
		record := acquire(ctx, stack)
		if record == nil {
			return middleware.Middleware{}, nil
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
		}), record
	}
	return middleware.Middleware{
		WrapGenerate: func(ctx context.Context, p middleware.WrapGenerateParams) (*provider.GenerateResult, error) {
			observer, record := recording(ctx)
			if record == nil {
				return p.DoGenerate(ctx)
			}
			return observer.WrapGenerate(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapGenerateParams{
				Model: identity, DoGenerate: func(generationCtx context.Context) (*provider.GenerateResult, error) {
					result, err := p.DoGenerate(ctx)
					record.RecordCatalog(generationCtx, selected.CatalogOutcome(err))
					return result, err
				},
			})
		},
		WrapStream: func(ctx context.Context, p middleware.WrapStreamParams) (*provider.StreamResult, error) {
			observer, record := recording(ctx)
			if record == nil {
				return p.DoStream(ctx)
			}
			return observer.WrapStream(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapStreamParams{
				Model: identity, DoStream: func(generationCtx context.Context) (*provider.StreamResult, error) {
					result, err := p.DoStream(ctx)
					record.RecordCatalog(generationCtx, selected.CatalogOutcome(err))
					return result, err
				},
			})
		},
	}
}

func customerGeneration(input agentmiddleware.GenerationFilterInput) agento11y.Generation {
	g := input.Generation
	g.Usage.InputSemantics = agento11y.TokenInputSemanticsInclusive
	return agento11y.Generation{Model: g.Model, Usage: g.Usage, CompletedAt: g.CompletedAt, StopReason: unifiedAgentStopReason(input.FinishReason)}
}
