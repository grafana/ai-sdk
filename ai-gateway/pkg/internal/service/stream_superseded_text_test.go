package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamSupersededText_AdapterBoundary(t *testing.T) {
	text := func(kind provider.StreamPartType, id, delta string) provider.StreamPart {
		return provider.StreamPart{Type: kind, ID: id, Delta: delta}
	}
	finish := provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}}
	preamble := []provider.StreamPart{
		text(provider.PartTextStart, "0", ""),
		text(provider.PartTextDelta, "0", "preamble-answer"),
		text(provider.PartTextStart, "1", ""),
		text(provider.PartTextDelta, "1", "final-answer"),
	}
	for _, tc := range []struct {
		name         string
		parts        []provider.StreamPart
		valid        bool
		observe      bool
		denyOnFinish bool
	}{
		{name: "retired block", parts: append(preamble, text(provider.PartTextEnd, "1", ""), finish), valid: true},
		{name: "retired block with observer", parts: append(preamble, text(provider.PartTextEnd, "1", ""), finish), valid: true, observe: true},
		{name: "retired block with finish inspector", parts: append(preamble, text(provider.PartTextEnd, "1", ""), finish), valid: true, denyOnFinish: true},
		{name: "late delta for a retired block with observer", parts: append(preamble, text(provider.PartTextDelta, "0", "late"), text(provider.PartTextEnd, "1", ""), finish), observe: true},
		{name: "newest block open at finish with observer", parts: append(preamble, finish), observe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &observabilityTestModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				ch := make(chan provider.StreamPart, len(tc.parts))
				for _, part := range tc.parts {
					ch <- part
				}
				close(ch)
				return &provider.StreamResult{Stream: ch}, nil
			}}
			models, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: "model"}, Model: model}})
			require.NoError(t, err)
			selector := execution.CatalogSelector(models)
			runtimeForAdapter := func(t *testing.T, acceptsSupersededText bool) *execution.Runtime {
				t.Helper()
				if !tc.observe && !tc.denyOnFinish {
					runtime, err := execution.New(execution.Config{Limits: execution.DefaultLimits, Selector: selector})
					require.NoError(t, err)
					return runtime
				}
				inspector := &interruptFinishInspector{denyFinish: tc.denyOnFinish, outcomes: make(chan extension.Outcome, 2)}
				observed, host := newExtensionRuntime(t, selector, inspector)
				t.Cleanup(func() {
					defer func() {
						ctx, cancel := context.WithTimeout(context.Background(), time.Second)
						defer cancel()
						host.Close(ctx)
						assert.Empty(t, inspector.outcomes, "extra observations")
					}()
					wantOutcome, wantFinishes := extension.OutcomeInvalidOutput, int32(0)
					if acceptsSupersededText && tc.valid {
						wantOutcome, wantFinishes = extension.OutcomeSuccess, 1
						if tc.denyOnFinish {
							wantOutcome = extension.OutcomeDenied
						}
					}
					select {
					case outcome := <-inspector.outcomes:
						assert.Equal(t, wantOutcome, outcome)
					case <-time.After(time.Second):
						t.Fatal("extension observation not delivered")
					}
					assert.Equal(t, wantFinishes, inspector.finishes.Load())
				})
				return observed.runtime
			}

			t.Run("ProviderWire", func(t *testing.T) {
				handler, err := providerv4.New(runtimeForAdapter(t, true))
				require.NoError(t, err)
				req := httptest.NewRequest(http.MethodPost, providerv4.LanguageModelPath, strings.NewReader(`{"prompt":[]}`))
				req.Header.Set(providerv4.HeaderSpecificationVersion, providerv4.SpecificationVersion)
				req.Header.Set(providerv4.HeaderModelID, "model")
				req.Header.Set(providerv4.HeaderStreaming, "true")
				body := serveSupersededText(t, handler, req)
				assert.Contains(t, body, "preamble-answer")
				switch {
				case tc.valid && tc.denyOnFinish:
					assert.NotContains(t, body, `"type":"finish"`)
					assert.True(t, strings.HasSuffix(body, "data: "+`{"type":"error","error":{"message":"forbidden","type":"forbidden","param":null,"code":"forbidden","statusCode":403,"retryable":false}}`+"\n\n"), body)
				case tc.valid:
					assert.NotContains(t, body, `{"type":"text-end","id":"0"}`)
					assert.Contains(t, body, `"delta":"final-answer"`)
					assert.Contains(t, body, `"unified":"stop"`)
					assert.NotContains(t, body, `"type":"error"`)
				default:
					assert.NotContains(t, body, `"type":"finish"`)
					assert.NotContains(t, body, `"delta":"late"`)
					assert.Contains(t, body, `"code":"internal_error"`)
				}
			})

			t.Run("Anthropic Messages", func(t *testing.T) {
				handler, err := messages.New(runtimeForAdapter(t, false))
				require.NoError(t, err)
				req := httptest.NewRequest(http.MethodPost, messages.Path, strings.NewReader(`{"model":"model","max_tokens":8,"messages":[{"role":"user","content":"hi"}],"stream":true}`))
				body := serveSupersededText(t, handler, req)
				assert.NotContains(t, body, "final-answer")
				assert.NotContains(t, body, "event: message_stop\n")
				assert.True(t, strings.HasSuffix(body, "event: error\ndata: "+`{"type":"error","error":{"type":"api_error","message":"internal error"}}`+"\n\n"), body)
			})

			t.Run("Chat Completions", func(t *testing.T) {
				handler, err := chatcompletions.New(runtimeForAdapter(t, false))
				require.NoError(t, err)
				req := httptest.NewRequest(http.MethodPost, chatcompletions.Path, strings.NewReader(`{"model":"model","messages":[{"role":"user","content":"hi"}],"stream":true}`))
				body := serveSupersededText(t, handler, req)
				assert.NotContains(t, body, "final-answer")
				assert.NotContains(t, body, "[DONE]")
				assert.True(t, strings.HasSuffix(body, "data: "+`{"error":{"message":"internal error","type":"server_error","param":null,"code":"internal_error"}}`+"\n\n"), body)
			})
		})
	}
}

func serveSupersededText(t *testing.T, handler http.Handler, req *http.Request) string {
	t.Helper()
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req.WithContext(callerContext(t, gatewayauth.ConfiguredAccounts)))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	return response.Body.String()
}
