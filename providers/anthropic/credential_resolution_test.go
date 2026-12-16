package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialResolution(t *testing.T) {
	type markerKey struct{}
	t.Setenv("ANTHROPIC_API_KEY", "ignored-ambient-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "ignored-ambient-token")
	const rejectedValue = "rejected-nonblank-token"
	cause := errors.New("source error with sensitive details")
	for _, streaming := range []bool{false, true} {
		for _, tc := range []struct {
			name                         string
			retry                        bool
			failOn                       int
			cancelLookup                 bool
			err                          error
			calls, requests, resolutions int
		}{
			{name: "rotates", retry: true, calls: 2, requests: 3, resolutions: 3},
			{name: "fails before first request", failOn: 1, err: cause, calls: 1, resolutions: 1},
			{name: "fails while caller cancels", cancelLookup: true, failOn: 1, err: cause, calls: 1, resolutions: 1},
			{name: "empty credential", failOn: 1, calls: 1, resolutions: 1},
			{name: "fails on retry", retry: true, failOn: 2, err: cause, calls: 1, requests: 1, resolutions: 2},
		} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, streaming), func(t *testing.T) {
				var requests, resolutions int
				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), markerKey{}, "request context"))
				defer cancel()
				client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
					_, _ = io.Copy(io.Discard, r.Body)
					_ = r.Body.Close()
					requests++
					assert.Equal(t, requests, resolutions)
					assert.Equal(t, fmt.Sprintf("Bearer token-%d", requests), r.Header.Get("Authorization"))
					assert.Equal(t, "per-call", r.Header.Get("X-Credential-Test"))
					assert.Empty(t, r.Header.Get("X-Api-Key"))
					assert.NotContains(t, r.Header.Get("Anthropic-Beta"), "oauth-2025-04-20")
					resp := transportResponse(r, streaming)
					if tc.retry && requests == 1 {
						_ = resp.Body.Close()
						resp.StatusCode = http.StatusServiceUnavailable
						resp.Header.Set("Content-Type", "application/json")
						resp.Header.Set("Retry-After-Ms", "1")
						resp.Body = io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"api_error","message":"retry"}}`))
					}
					return resp, nil
				})}
				m, err := NewWithAuthTokenFunc("claude-sonnet-4-6", func(ctx context.Context) (string, error) {
					resolutions++
					assert.Equal(t, "request context", ctx.Value(markerKey{}))
					if resolutions == tc.failOn {
						if tc.cancelLookup {
							cancel()
						}
						if tc.err != nil {
							return rejectedValue, tc.err
						}
						return "  ", nil
					}
					return fmt.Sprintf("token-%d", resolutions), nil
				}, WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(2), option.WithHeader("Authorization", "Bearer configured-key"), option.WithHeader("X-Credential-Test", "configured")))
				require.NoError(t, err)
				assert.Zero(t, resolutions)
				call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, MaxOutputTokens: new(64), Headers: map[string]string{"X-Credential-Test": "per-call", "Authorization": "Bearer supplied-key", "X-Api-Key": "supplied-legacy-key"}}
				for range tc.calls {
					if streaming {
						var result *provider.StreamResult
						result, err = m.DoStream(ctx, call)
						if err == nil {
							var finished bool
							for part := range result.Stream {
								assert.NotEqual(t, provider.PartError, part.Type)
								finished = finished || part.Type == provider.PartFinish
							}
							assert.True(t, finished, "stream should finish")
						}
					} else {
						_, err = m.DoGenerate(ctx, call)
					}
					if tc.failOn == 0 {
						require.NoError(t, err)
					} else {
						var apiErr *provider.APICallError
						require.ErrorAs(t, err, &apiErr)
						assert.False(t, apiErr.IsRetryable)
						encoded, marshalErr := json.Marshal(apiErr)
						require.NoError(t, marshalErr)
						assert.NotContains(t, err.Error(), rejectedValue)
						assert.NotContains(t, string(encoded), rejectedValue)
						if tc.err != nil {
							assert.ErrorIs(t, err, tc.err)
							assert.NotContains(t, err.Error(), tc.err.Error())
							assert.NotContains(t, string(encoded), tc.err.Error())
						}
					}
				}
				assert.Equal(t, tc.requests, requests)
				assert.Equal(t, tc.resolutions, resolutions)
			})
		}
	}
}

func TestCredentialResolution_OverridesSDKFederation(t *testing.T) {
	cause := errors.New("credential lookup failed")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "sends only the supplied bearer"},
		{name: "does not attempt federation on source failure", err: cause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests, federations int
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				_ = r.Body.Close()
				requests++
				assert.Equal(t, "Bearer supplied-token", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Anthropic-Beta"))
				return transportResponse(r, false), nil
			})}
			federation := option.WithFederationTokenProvider(func(context.Context) (string, error) {
				federations++
				return "", errors.New("unexpected federation attempt")
			}, option.FederationOptions{FederationRuleID: "rule", OrganizationID: "org"})
			m, err := NewWithAuthTokenFunc("claude-sonnet-4-6", func(context.Context) (string, error) {
				return "supplied-token", tc.err
			}, WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(1), federation))
			require.NoError(t, err)
			_, err = m.DoGenerate(t.Context(), provider.CallOptions{
				Prompt:          []provider.Message{provider.UserText("hi")},
				MaxOutputTokens: new(64),
			})
			assert.Zero(t, federations)
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
				assert.Zero(t, requests)
			} else {
				require.NoError(t, err)
				assert.Equal(t, 1, requests)
			}
		})
	}
}
