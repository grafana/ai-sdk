package service

import (
	"context"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/clientagent"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/middleware"
	agentmiddleware "github.com/grafana/ai-sdk/middleware/agentobservability"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/trace"
)

type recordingClientResolver func(ctx context.Context, stack customertelemetry.Stack, routingCountersOnly bool) *customertelemetry.Recording

func customerObserver(acquire recordingClientResolver, selected execution.Selection, label string, drain time.Duration) middleware.Middleware {
	model := selected.Model
	identity := middleware.Wrap(middleware.WrapOptions{Model: model, ProviderID: "gateway", ModelID: label})
	recording := func(ctx context.Context) (middleware.Middleware, *customertelemetry.Recording, codingagentkeys.OwnerAccount) {
		caller, _ := auth.CallerFromContext(ctx)
		stack, err := customertelemetry.StackFromCaller(caller)
		if err != nil {
			return middleware.Middleware{}, nil, codingagentkeys.OwnerAccount{}
		}
		catalog, named := StackCatalogFromContext(ctx)
		hints, _ := clientagent.FromContext(ctx)
		allowOptOut := catalog.Spec.AllowClientObservabilityOptOut
		countersOnly := selected.Source == execution.SourceStackCatalog && named && hints.CLICapture && (allowOptOut == nil || *allowOptOut)
		record := acquire(ctx, stack, countersOnly)
		if record == nil || record.Client == nil {
			return middleware.Middleware{}, record, codingagentkeys.OwnerAccount{}
		}
		var account codingagentkeys.OwnerAccount
		attribution := agentmiddleware.ContextInfo{ConversationID: observationCorrelationID(ctx)}
		if named {
			if conversation, agent := hints.Attribution(caller.Identity, catalog.Name); agent != "" {
				attribution.ConversationID, attribution.AgentName = conversation, agent
				info, _ := types.AuthInfoFrom(ctx)
				account = codingagentkeys.OwnerAccountFromAuth(info, stack.Namespace(), caller.Identity)
			}
		}
		return agentmiddleware.RecordingMiddleware(agentmiddleware.RecordingOptions{
			StreamDrainTimeout: drain,
			IdentitySource:     agentmiddleware.IdentityRequested,
			ContextSource:      agentmiddleware.ContextProvidedOnly,
			ClientResolver:     func(context.Context) *agento11y.Client { return record.Client },
			ContextProvider: func(context.Context) agentmiddleware.ContextInfo {
				return attribution
			},
			GenerationFilter: func(input agentmiddleware.GenerationFilterInput) agento11y.Generation {
				if input.Canceled {
					record.MarkCanceled()
				}
				return customerGeneration(input, attribution)
			},
			OnRecordComplete: record.Complete,
		}), record, account
	}
	return middleware.Middleware{
		WrapGenerate: func(ctx context.Context, p middleware.WrapGenerateParams) (*provider.GenerateResult, error) {
			observer, record, account := recording(ctx)
			if record == nil {
				return p.DoGenerate(ctx)
			}
			if record.Client == nil {
				defer record.Complete()
				result, err := p.DoGenerate(ctx)
				record.RecordCatalog(ctx, selected.CatalogOutcome(err))
				return result, err
			}
			return observer.WrapGenerate(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapGenerateParams{
				Model: identity, DoGenerate: func(generationCtx context.Context) (*provider.GenerateResult, error) {
					customertelemetry.MarkOwnerAccount(generationCtx, account)
					result, err := p.DoGenerate(ctx)
					record.RecordCatalog(generationCtx, selected.CatalogOutcome(err))
					return result, err
				},
			})
		},
		WrapStream: func(ctx context.Context, p middleware.WrapStreamParams) (*provider.StreamResult, error) {
			observer, record, account := recording(ctx)
			if record == nil {
				return p.DoStream(ctx)
			}
			if record.Client == nil {
				defer record.Complete()
				result, err := p.DoStream(ctx)
				record.RecordCatalog(ctx, selected.CatalogOutcome(err))
				return result, err
			}
			return observer.WrapStream(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), middleware.WrapStreamParams{
				Model: identity, DoStream: func(generationCtx context.Context) (*provider.StreamResult, error) {
					customertelemetry.MarkOwnerAccount(generationCtx, account)
					result, err := p.DoStream(ctx)
					record.RecordCatalog(generationCtx, selected.CatalogOutcome(err))
					return result, err
				},
			})
		},
	}
}

func customerGeneration(input agentmiddleware.GenerationFilterInput, attribution agentmiddleware.ContextInfo) agento11y.Generation {
	g := input.Generation
	g.Usage.InputSemantics = agento11y.TokenInputSemanticsInclusive
	return agento11y.Generation{
		Model: g.Model, Usage: g.Usage, CompletedAt: g.CompletedAt, StopReason: unifiedAgentStopReason(input.FinishReason),
		ConversationID: attribution.ConversationID, AgentName: attribution.AgentName,
	}
}
