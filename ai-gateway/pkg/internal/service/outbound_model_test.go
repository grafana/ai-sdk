//go:debug x509usefallbackroots=1

package service

import (
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	server.Close()
	x509.SetFallbackRoots(roots)

	os.Exit(m.Run())
}

func TestAnthropicModel_HardenedResponseBoundaries(t *testing.T) {
	validUnary := `{"id":"msg_test","type":"message","role":"assistant","content":[{"type":"text","text":"Hello"}],"model":"backend-private","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`

	t.Run("unary exact limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, validUnary)
		}))
		defer server.Close()
		model := hardenedTestModel(t, server, int64(len(validUnary)), time.Second, "anthropic")
		result, err := model.DoGenerate(context.Background(), modelTestOptions())
		require.NoError(t, err)
		require.NotNil(t, result)
	})

	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{name: "unary success over limit", status: http.StatusOK, contentType: "application/json", body: validUnary},
		{name: "unary error over limit", status: http.StatusBadGateway, contentType: "application/json", body: strings.Repeat("x", 512)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			model := hardenedTestModel(t, server, 128, time.Second, "anthropic")
			result, err := model.DoGenerate(context.Background(), modelTestOptions())
			assert.Nil(t, result)
			require.ErrorIs(t, err, outbound.ErrResponseTooLarge)
		})
	}
}

func TestAnthropicModel_HardenedErrorStatus(t *testing.T) {
	const errorBody = `{"type":"error","error":{"type":"api_error","message":"provider unavailable"}}`
	for _, name := range []string{"direct", "foundry", "vertex"} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			padding := [...]string{"  ", " ", ""}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"access_token":"synthetic","token_type":"Bearer","expires_in":3600}`)
					return
				}
				if name == "vertex" {
					assert.Equal(t, "Bearer synthetic", r.Header.Get("Authorization"))
				} else {
					assert.Equal(t, "fixture-key", r.Header.Get("X-Api-Key"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, errorBody+padding[(requests.Add(1)-1)%3])
			}))
			defer server.Close()
			client, err := outbound.NewModelClient(time.Second, int64(len(errorBody)+1))
			require.NoError(t, err)
			settings := nativemodel.Config{APIKey: "fixture-key", BaseURL: server.URL}
			var model provider.LanguageModel
			switch name {
			case "direct":
				model = nativemodel.NewAnthropic(settings, "claude-sonnet-4-6", client)
			case "foundry":
				model, err = nativemodel.NewFoundry(settings, "claude-sonnet-4-6", "fixture-deployment", client)
			case "vertex":
				base := client.Transport
				client.Transport = selectionTransport(func(r *http.Request) (*http.Response, error) {
					local := r.Clone(r.Context())
					if r.URL.Host == "oauth2.googleapis.com" {
						local.URL.Path = "/token"
					}
					local.URL.Scheme, local.URL.Host = "http", server.Listener.Addr().String()
					return base.RoundTrip(local)
				})
				account := config.ResolvedVertex{Auth: config.VertexServiceAccount, Project: "fixture", Location: "global", ServiceAccountKey: vertexFixtureKey(t, "fixture@example.test")}
				model, err = nativemodel.NewVertex(t.Context(), account, config.VertexPublisherAnthropic, "claude-sonnet-4-6", client)
			}
			require.NoError(t, err)

			for _, stream := range []bool{false, true} {
				call := func() error {
					if stream {
						result, err := model.DoStream(t.Context(), modelTestOptions())
						assert.Nil(t, result)
						return err
					}
					result, err := model.DoGenerate(t.Context(), modelTestOptions())
					assert.Nil(t, result)
					return err
				}
				assert.ErrorIs(t, call(), outbound.ErrResponseTooLarge, "stream=%t", stream)
				for _, boundary := range []string{"exact", "under"} {
					var apiErr *provider.APICallError
					require.ErrorAs(t, call(), &apiErr, "stream=%t boundary=%s", stream, boundary)
					assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
					assert.JSONEq(t, errorBody, apiErr.ResponseBody)
					assert.True(t, apiErr.IsRetryable)
				}
			}
			assert.EqualValues(t, 6, requests.Load())
		})
	}
}

func TestAnthropicModel_HardenedErrorReadFailureFallback(t *testing.T) {
	const body = `{"type":"error","error":{"type":"authentication_error","message":"not authorized"}}`
	for _, tc := range []struct {
		name        string
		contentType string
		interrupted bool
		stream      bool
	}{
		{name: "interrupted", contentType: "application/json", interrupted: true},
		{name: "complete", contentType: "application/json"},
		{name: "interrupted stream", contentType: "application/json", interrupted: true, stream: true},
		{name: "complete stream", contentType: "application/json", stream: true},
		{name: "interrupted SSE-labeled", contentType: "text/event-stream", interrupted: true},
		{name: "complete SSE-labeled", contentType: "text/event-stream"},
		{name: "interrupted SSE-labeled stream", contentType: "text/event-stream", interrupted: true, stream: true},
		{name: "complete SSE-labeled stream", contentType: "text/event-stream", stream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				if tc.interrupted {
					w.Header().Set("Content-Length", fmt.Sprint(len(body)+1))
				}
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			primary := hardenedTestModel(t, server, int64(len(body)+2), time.Second, "anthropic")
			backupResult := &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "backup"}}}
			backup := &observabilityTestModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
				return backupResult, nil
			}, stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return fallbackParts(provider.StreamPart{Type: provider.PartTextDelta, Delta: "backup"}), nil
			}}
			chain, err := composeCandidates([]provider.LanguageModel{primary, backup}, []config.Primary{{Model: "primary"}, {Model: "backup"}}, nil)
			require.NoError(t, err)
			var attempts []fallback.Attempt
			ctx := fallback.WithAttemptObserver(t.Context(), func(_ context.Context, attempt fallback.Attempt) {
				attempts = append(attempts, attempt)
			})
			var result *provider.GenerateResult
			var streamResult *provider.StreamResult
			if tc.stream {
				streamResult, err = chain.DoStream(ctx, modelTestOptions())
			} else {
				result, err = chain.DoGenerate(ctx, modelTestOptions())
			}
			require.NotEmpty(t, attempts)
			if tc.interrupted {
				require.ErrorIs(t, attempts[0].Err, io.ErrUnexpectedEOF)
				assert.NotErrorIs(t, attempts[0].Err, outbound.ErrResponseTooLarge)
				assert.Equal(t, execution.CategoryInternal, execution.ClassifyProvider(attempts[0].Err))
				assert.True(t, attempts[0].WillFallback)
				require.NoError(t, err)
				if !tc.stream {
					assert.Equal(t, backupResult, result)
					return
				}
				var text string
				for part := range streamResult.Stream {
					text += part.Delta
				}
				assert.Equal(t, "backup", text)
				return
			}
			var apiErr *provider.APICallError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
			assert.JSONEq(t, body, apiErr.ResponseBody)
			assert.False(t, apiErr.IsRetryable)
			assert.False(t, attempts[0].WillFallback)
			assert.Len(t, attempts, 1)
			assert.Nil(t, result)
			assert.Nil(t, streamResult)
		})
	}
}

func TestAnthropicModel_HardenedTimeoutAndUnboundedStream(t *testing.T) {
	t.Run("stream header timeout allows fallback within deadline", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			_, _ = io.Copy(io.Discard, request.Body)
			<-request.Context().Done()
		}))
		t.Cleanup(server.Close)
		primary := hardenedTestModel(t, server, 1024, 50*time.Millisecond, "anthropic")
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		deadline, _ := ctx.Deadline()
		backup := &observabilityTestModel{stream: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			got, _ := ctx.Deadline()
			assert.Equal(t, deadline, got)
			assert.NoError(t, ctx.Err())
			return fallbackParts(provider.StreamPart{Type: provider.PartTextDelta, Delta: "backup"}), nil
		}}
		chain, err := composeCandidates([]provider.LanguageModel{primary, backup}, []config.Primary{{Model: "primary"}, {Model: "backup"}}, nil)
		require.NoError(t, err)
		var attempts []fallback.Attempt
		ctx = fallback.WithAttemptObserver(ctx, func(_ context.Context, attempt fallback.Attempt) {
			attempts = append(attempts, attempt)
		})
		result, err := chain.DoStream(ctx, modelTestOptions())
		require.NoError(t, err)
		var text string
		for part := range result.Stream {
			text += part.Delta
		}
		assert.Equal(t, "backup", text)
		require.Len(t, attempts, 2)
		assert.True(t, attempts[0].WillFallback)
		assert.ErrorContains(t, attempts[0].Err, "timeout awaiting response headers")
		assert.Equal(t, execution.CategoryTimeout, execution.ClassifyProvider(attempts[0].Err))
	})

	t.Run("stream above the response bound", func(t *testing.T) {
		initial := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"backend-private\",\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n"
		delta := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"" + strings.Repeat("x", 256) + "\"}}\n\n"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, initial)
			_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			_, _ = fmt.Fprint(w, delta)
		}))
		defer server.Close()
		model := hardenedTestModel(t, server, int64(len(initial)+32), time.Second, "anthropic")
		result, err := model.DoStream(context.Background(), modelTestOptions())
		require.NoError(t, err)
		var text string
		for part := range result.Stream {
			if part.Type == provider.PartError && part.APICallError != nil {
				assert.NotErrorIs(t, part.APICallError, outbound.ErrResponseTooLarge)
			}
			if part.Type == provider.PartTextDelta {
				text += part.Delta
			}
		}
		assert.Equal(t, strings.Repeat("x", 256), text)
	})
}

func hardenedTestModel(t *testing.T, server *httptest.Server, limit int64, headerTimeout time.Duration, providerType string) provider.LanguageModel {
	t.Helper()
	client, err := outbound.NewModelClient(headerTimeout, limit)
	require.NoError(t, err)
	file := config.File{
		Models: map[string]config.Model{"public": {Name: "Public", Primary: config.Primary{Provider: "provider", Model: "backend-private"}}},
	}
	modelCatalog, err := BuildCatalog(t.Context(), file, map[string]config.ResolvedProvider{
		"provider": {Type: providerType, APIKey: "explicit-key", BaseURL: server.URL},
	}, client, identityModelFactory)
	require.NoError(t, err)
	resolved, err := modelCatalog.ResolveModel(context.Background(), "public")
	require.NoError(t, err)
	return resolved.Model
}

func modelTestOptions() provider.CallOptions {
	maxTokens := 64
	return provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}, MaxOutputTokens: &maxTokens}
}

func TestOpenAICompatibleModel_UsesHardenedClient(t *testing.T) {
	body := `{"id":"chatcmpl-test","object":"chat.completion","created":1,"model":"backend-private","choices":[{"index":0,"message":{"role":"assistant","content":"` + strings.Repeat("x", 512) + `"},"finish_reason":"stop"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, body)
	}))
	defer server.Close()
	_, err := hardenedTestModel(t, server, 128, time.Second, "openai-compatible").DoGenerate(context.Background(), modelTestOptions())
	require.Error(t, err)
	assert.ErrorIs(t, err, outbound.ErrResponseTooLarge)
}

func TestOpenAIModel_UsesHardenedClient(t *testing.T) {
	t.Run("response-header timeout", func(t *testing.T) {
		arrived := make(chan struct{}, 1)
		release := make(chan struct{})
		server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			arrived <- struct{}{}
			select {
			case <-req.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(server.Close)
		defer close(release)
		model := hardenedTestModel(t, server, 1024, 100*time.Millisecond, "openai")
		_, err := model.DoGenerate(t.Context(), modelTestOptions())
		require.ErrorContains(t, err, "timeout awaiting response headers")
		assert.Len(t, arrived, 1)
	})

	t.Run("unary response bound", func(t *testing.T) {
		body := `{"id":"resp_test","object":"response","created_at":1,"status":"completed","model":"backend-private","output":[{"id":"msg_test","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","annotations":[],"text":"` + strings.Repeat("x", 512) + `"}]}]}`
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, body)
		}))
		defer server.Close()
		_, err := hardenedTestModel(t, server, 128, time.Second, "openai").DoGenerate(context.Background(), modelTestOptions())
		assert.ErrorIs(t, err, outbound.ErrResponseTooLarge)
	})

	t.Run("stream above the response bound", func(t *testing.T) {
		initial := "event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"resp_test\",\"object\":\"response\",\"created_at\":1,\"status\":\"in_progress\",\"model\":\"backend-private\",\"output\":[]}}\n\n"
		delta := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"item_id\":\"msg_test\",\"output_index\":0,\"content_index\":0,\"delta\":\"" + strings.Repeat("x", 256) + "\"}\n\n"
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, initial)
			_, _ = fmt.Fprint(w, delta)
		}))
		defer server.Close()
		result, err := hardenedTestModel(t, server, int64(len(initial)+32), time.Second, "openai").DoStream(context.Background(), modelTestOptions())
		require.NoError(t, err)
		var text string
		for part := range result.Stream {
			if part.Type == provider.PartError && part.APICallError != nil {
				assert.NotErrorIs(t, part.APICallError, outbound.ErrResponseTooLarge)
			}
			if part.Type == provider.PartTextDelta {
				text += part.Delta
			}
		}
		assert.Equal(t, strings.Repeat("x", 256), text)
	})

	t.Run("redirect rejection", func(t *testing.T) {
		redirected := 0
		target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected++ }))
		defer target.Close()
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", target.URL+"/responses")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		_, err := hardenedTestModel(t, server, 1024, time.Second, "openai").DoGenerate(context.Background(), modelTestOptions())
		require.Error(t, err)
		assert.Zero(t, redirected)
	})
}
