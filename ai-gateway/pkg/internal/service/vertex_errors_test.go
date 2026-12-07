package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

func TestVertexSetupError_ProjectsOnlyMarkedErrors(t *testing.T) {
	privateCause := errors.New("synthetic credential-source detail")
	native := provider.NewAPICallError(provider.APICallErrorOptions{Message: privateCause.Error(), StatusCode: 401, Cause: privateCause})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	markedContextError := func(cause error) error {
		return &url.Error{Op: "Post", URL: "https://example.test", Err: fmt.Errorf("%w: %w", anthropic.ErrVertexTokenSource, errors.Join(cause, privateCause))}
	}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		in   error
		want error
	}{
		{"nil", t.Context(), nil, nil},
		{"native inference error", t.Context(), native, native},
		{"native error on canceled caller", canceled, native, native},
		{"managed token wait deadline", t.Context(), markedContextError(context.DeadlineExceeded), context.DeadlineExceeded},
		{"source cancellation", t.Context(), markedContextError(context.Canceled), context.Canceled},
		{"caller cancellation wins", canceled, markedContextError(context.DeadlineExceeded), context.Canceled},
		{"unmarked caller deadline", t.Context(), context.DeadlineExceeded, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := vertexSetupError(tc.ctx, tc.in)
			assert.Equal(t, tc.want, got)
			if got != nil && tc.ctx.Err() == nil {
				assert.Equal(t, execution.ClassifyProvider(tc.in), execution.ClassifyProvider(got))
			}
		})
	}
	before := &url.Error{Op: "Post", URL: "https://example.test/synthetic-detail", Err: os.ErrDeadlineExceeded}
	marked := &url.Error{Op: before.Op, URL: before.URL, Err: fmt.Errorf("%w: %w", anthropic.ErrVertexTokenSource, before.Err)}
	got := vertexSetupError(t.Context(), marked)
	assert.Equal(t, context.DeadlineExceeded, got)
	assert.Equal(t, execution.ClassifyProvider(before), execution.ClassifyProvider(got))
	assert.Equal(t, execution.FallbackDecider(before), execution.FallbackDecider(got))

	nonretryable := vertexSetupError(t.Context(), errors.Join(anthropic.ErrVertexTokenSource, native))
	assert.Equal(t, execution.FallbackDecider(native), execution.FallbackDecider(nonretryable))
	assert.Equal(t, execution.ClassifyProvider(native), execution.ClassifyProvider(nonretryable))
	assertSafeAuthProjection(t, nonretryable, privateCause)
}

func TestVertexSetupError_PreservesTypedDecisions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cause    error
		category execution.Category
		retry    bool
	}{
		{"nonretryable", provider.NewAPICallError(provider.APICallErrorOptions{Message: "synthetic typed credential-source detail", StatusCode: http.StatusForbidden}), execution.CategoryFailedDependency, false},
		{"net timeout", os.ErrDeadlineExceeded, execution.CategoryTimeout, true},
	} {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, streaming), func(t *testing.T) {
				const endpoint = "https://example.test/synthetic-private-target"
				prior := &url.Error{Op: "Post", URL: endpoint, Err: tc.cause}
				marked := &url.Error{Op: prior.Op, URL: prior.URL, Err: fmt.Errorf("%w: %w", anthropic.ErrVertexTokenSource, tc.cause)}
				require.NotErrorIs(t, marked, context.DeadlineExceeded)
				vertex := vertexModel{LanguageModel: &observabilityTestModel{
					generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return nil, marked },
					stream:   func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return nil, marked },
				}}
				backup := &observabilityTestModel{
					generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
						return &provider.GenerateResult{}, nil
					},
					stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
						return fallbackParts(provider.StreamPart{Type: provider.PartFinish}), nil
					},
				}
				chain, err := fallback.New(vertex, backup)
				require.NoError(t, err)
				attempts, err := captureVertexErrorAttempts(t, chain.WithDecider(execution.FallbackDecider), streaming)
				if tc.retry {
					require.NoError(t, err)
					require.Len(t, attempts, 2)
					assert.Equal(t, fallback.AttemptSelected, attempts[1].Outcome)
				} else {
					require.Error(t, err)
					require.Len(t, attempts, 1)
				}
				assert.Equal(t, tc.retry, attempts[0].WillFallback)
				assert.Equal(t, execution.Category(tc.category), execution.ClassifyProvider(prior))
				assert.Equal(t, tc.retry, execution.FallbackDecider(prior))
				for _, observed := range []error{attempts[0].Err, attempts[0].SourceErr} {
					assert.Equal(t, tc.category, execution.ClassifyProvider(observed))
					assert.Equal(t, tc.retry, execution.FallbackDecider(observed))
					assert.NotContains(t, observed.Error(), endpoint)
					assert.NotErrorIs(t, observed, tc.cause)
					assert.Nil(t, errors.Unwrap(observed))
				}
			})
		}
	}
}

func TestVertexCredentialFailures_BeforeFallbackObservation(t *testing.T) {
	const marker = "dummy-credential-source-detail"
	sourceErr := errors.New(marker)
	key := vertexFixtureKey(t, "fixture@example.test")
	adcFile := filepath.Join(t.TempDir(), "adc.json")
	require.NoError(t, os.WriteFile(adcFile, []byte(key), 0o600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adcFile)

	for _, tc := range []struct {
		name string
		auth config.VertexAuth
	}{
		{"OAuth response", config.VertexServiceAccount},
		{"opaque deployment token-source error", config.VertexDeploymentIdentity},
	} {
		for _, streaming := range []bool{false, true} {
			for _, exhausted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stream=%t/exhausted=%t", tc.name, streaming, exhausted), func(t *testing.T) {
					var tokens, inference, backups atomic.Int32
					client := &http.Client{Transport: selectionTransport(func(r *http.Request) (*http.Response, error) {
						defer func() { _ = r.Body.Close() }()
						if r.URL.Host != "oauth2.googleapis.com" {
							inference.Add(1)
							return nil, errors.New("unexpected inference request")
						}
						tokens.Add(1)
						if tc.auth == config.VertexDeploymentIdentity {
							return nil, sourceErr
						}
						return &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": {"application/json"}},
							Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant","error_description":"` + marker + `"}`)), Request: r}, nil
					})}
					account := config.ResolvedVertex{Auth: tc.auth, Project: "fixture-project", Location: "global"}
					if tc.auth == config.VertexServiceAccount {
						account.ServiceAccountKey = key
					}
					backupErr := provider.NewAPICallError(provider.APICallErrorOptions{Message: "native downstream failure", StatusCode: 503})
					backup := &observabilityTestModel{
						generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
							backups.Add(1)
							if exhausted {
								return nil, backupErr
							}
							return &provider.GenerateResult{FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
						},
						stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
							backups.Add(1)
							if exhausted {
								return nil, backupErr
							}
							return fallbackParts(provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}}), nil
						},
					}
					candidate := vertexErrorRoute(t, account, client, backup)
					attempts, err := captureVertexErrorAttempts(t, candidate, streaming)
					require.Len(t, attempts, 2)
					assert.Equal(t, "anthropic.vertex", attempts[0].Provider)
					assert.Equal(t, "claude-sonnet-4-6", attempts[0].ModelID)
					assert.Equal(t, fallback.AttemptFailed, attempts[0].Outcome)
					assert.True(t, attempts[0].WillFallback)
					for _, observed := range []error{attempts[0].Err, attempts[0].SourceErr} {
						assertSafeAuthProjection(t, observed, sourceErr)
						assert.True(t, execution.FallbackDecider(observed))
						assert.Equal(t, execution.CategoryUpstream, execution.ClassifyProvider(observed))
					}
					assert.EqualValues(t, 1, tokens.Load())
					assert.Zero(t, inference.Load())
					assert.EqualValues(t, 1, backups.Load())
					if exhausted {
						require.ErrorIs(t, err, backupErr)
						assert.NotContains(t, err.Error(), marker)
						assert.NotErrorIs(t, err, sourceErr)
						assert.Equal(t, execution.CategoryOverload, execution.ClassifyProvider(err))
						assert.Same(t, backupErr, attempts[1].SourceErr)
					} else {
						require.NoError(t, err)
						assert.Equal(t, fallback.AttemptSelected, attempts[1].Outcome)
						assert.NoError(t, attempts[1].Err)
					}
				})
			}
		}
	}
}

func TestVertexInferenceFailures_RetainNativeErrorAndDecision(t *testing.T) {
	const nativeBody = `{"type":"error","error":{"type":"authentication_error","message":"dummy-credential-source-detail is native inference content"}}`
	key := vertexFixtureKey(t, "fixture@example.test")
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", streaming), func(t *testing.T) {
			var tokens, inference atomic.Int32
			client := &http.Client{Transport: selectionTransport(func(r *http.Request) (*http.Response, error) {
				defer func() { _ = r.Body.Close() }()
				status, body := 200, `{"access_token":"synthetic","token_type":"Bearer","expires_in":3600}`
				switch r.URL.Host {
				case "oauth2.googleapis.com":
					tokens.Add(1)
				case "aiplatform.googleapis.com":
					inference.Add(1)
					assert.Equal(t, "Bearer synthetic", r.Header.Get("Authorization"))
					status, body = 401, nativeBody
				default:
					return nil, errors.New("unexpected fixture request")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			account := config.ResolvedVertex{Auth: config.VertexServiceAccount, Project: "fixture-project", Location: "global", ServiceAccountKey: key}
			candidate := vertexErrorRoute(t, account, client, &observabilityTestModel{})
			attempts, err := captureVertexErrorAttempts(t, candidate, streaming)
			require.Error(t, err)
			require.Len(t, attempts, 1)
			assert.False(t, attempts[0].WillFallback)
			assert.Equal(t, execution.CategoryFailedDependency, execution.ClassifyProvider(err))
			assert.EqualValues(t, 1, tokens.Load())
			assert.EqualValues(t, 1, inference.Load())
			for _, observed := range []error{attempts[0].Err, attempts[0].SourceErr} {
				var api *provider.APICallError
				require.ErrorAs(t, observed, &api)
				assert.Equal(t, 401, api.StatusCode)
				assert.Contains(t, api.ResponseBody, "dummy-credential-source-detail is native inference content")
				assert.NotEmpty(t, api.Data)
				assert.NotNil(t, api.Unwrap())
				assert.Equal(t, "authentication_error", execution.Summary(observed).Type)
				assert.NotErrorIs(t, observed, anthropic.ErrVertexTokenSource)
			}
		})
	}
}

func assertSafeAuthProjection(t *testing.T, err, privateCause error) {
	t.Helper()
	var api *provider.APICallError
	require.ErrorAs(t, err, &api)
	assert.Equal(t, "upstream token exchange failed", api.Message)
	assert.Empty(t, api.ResponseBody)
	assert.Empty(t, api.Data)
	assert.Nil(t, api.Unwrap())
	assert.NotErrorIs(t, err, privateCause)
	assert.NotErrorIs(t, err, anthropic.ErrVertexTokenSource)
	assert.NotContains(t, err.Error(), privateCause.Error())
}

func vertexErrorRoute(t *testing.T, account config.ResolvedVertex, client *http.Client, backup provider.LanguageModel) provider.LanguageModel {
	t.Helper()
	file := config.File{Models: map[string]config.Model{"public": {Name: "Public", Primary: config.Primary{Provider: "vertex", Publisher: new(config.VertexPublisherAnthropic), Model: "claude-sonnet-4-6"}, Fallback: []config.Primary{{Provider: "backup", Model: "other"}}}}}
	providers := map[string]config.ResolvedProvider{"vertex": {Type: "vertex", Vertex: &account}, "backup": {Type: "anthropic", APIKey: "fixture"}}
	models, err := buildOperatorCatalog(file, providers, client, func(nativemodel.Config, string, *http.Client) provider.LanguageModel { return backup },
		func(_ string, account config.ResolvedVertex, publisher config.VertexPublisher, model string) (provider.LanguageModel, error) {
			return nativemodel.NewVertex(t.Context(), account, publisher, model, client)
		}, ConfiguredIdentity)
	require.NoError(t, err)
	resolved, err := models.ResolveModel(t.Context(), "public")
	require.NoError(t, err)
	return resolved.Model
}

func captureVertexErrorAttempts(t *testing.T, model provider.LanguageModel, streaming bool) ([]fallback.Attempt, error) {
	t.Helper()
	var attempts []fallback.Attempt
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = fallback.WithAttemptObserver(ctx, func(_ context.Context, attempt fallback.Attempt) { attempts = append(attempts, attempt) })
	options := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, MaxOutputTokens: new(16)}
	if !streaming {
		_, err := model.DoGenerate(ctx, options)
		return attempts, err
	}
	result, err := model.DoStream(ctx, options)
	if err == nil {
		for range result.Stream {
		}
	}
	return attempts, err
}
