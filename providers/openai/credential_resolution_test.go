package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialResolution(t *testing.T) {
	type markerKey struct{}
	t.Setenv("OPENAI_API_KEY", "ignored-ambient-key")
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
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					_, _ = io.Copy(io.Discard, r.Body)
					_ = r.Body.Close()
					requests++
					assert.Equal(t, requests, resolutions)
					assert.Equal(t, fmt.Sprintf("Bearer token-%d", requests), r.Header.Get("Authorization"))
					assert.Equal(t, "per-call", r.Header.Get("X-Credential-Test"))
					resp := transportResponse(r, streaming)
					if tc.retry && requests == 1 {
						_ = resp.Body.Close()
						resp.StatusCode = http.StatusServiceUnavailable
						resp.Header.Set("Content-Type", "application/json")
						resp.Header.Set("Retry-After-Ms", "1")
						resp.Body = io.NopCloser(strings.NewReader(`{"error":{"type":"server_error","message":"retry"}}`))
					}
					return resp, nil
				})}
				m, err := NewResponsesWithAPIKeyFunc("gpt-4o", func(ctx context.Context) (string, error) {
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
				call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, Headers: map[string]string{"X-Credential-Test": "per-call", "Authorization": "Bearer supplied-key"}}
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
