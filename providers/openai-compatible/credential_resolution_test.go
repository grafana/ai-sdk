package openaicompatible

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialResolution(t *testing.T) {
	type markerKey struct{}

	const rejectedValue = "rejected-nonblank-token"
	cause := errors.New("source error with sensitive details")
	for _, tc := range []struct {
		name                  string
		failOn                int
		cancelLookup          bool
		err                   error
		requests, resolutions int
	}{
		{name: "rotates across calls and core retries", requests: 3, resolutions: 3},
		{name: "first unary attempt fails", failOn: 1, err: cause, resolutions: 1},
		{name: "fails while caller cancels", cancelLookup: true, failOn: 1, err: cause, resolutions: 1},
		{name: "empty token on core retry", failOn: 3, requests: 2, resolutions: 3},
		{name: "source error on core retry", failOn: 3, err: cause, requests: 2, resolutions: 3},
		{name: "caller cancellation wins on core retry", cancelLookup: true, failOn: 3, err: cause, requests: 2, resolutions: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests, resolutions int
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), markerKey{}, "request context"))
			defer cancel()
			frames := []byte("data: {\"id\":\"chatcmpl_1\",\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				_ = r.Body.Close()
				requests++
				assert.Equal(t, requests, resolutions)
				assert.Equal(t, fmt.Sprintf("Bearer token-%d", requests), r.Header.Get("Authorization"))
				assert.Equal(t, "per-call", r.Header.Get("X-Credential-Test"))
				payload := []byte(`{"id":"chatcmpl_1","choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}`)
				status, contentType := http.StatusOK, "application/json"
				if requests == 2 {
					status, payload = http.StatusServiceUnavailable, []byte(`{"error":{"message":"retry"}}`)
				} else if requests > 2 {
					payload, contentType = frames, "text/event-stream"
				}
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{"Content-Type": {contentType}, "Retry-After-Ms": {"1"}},
					Body:       io.NopCloser(bytes.NewReader(payload)),
					Request:    r,
				}, nil
			})}
			m := New("test-model", WithBaseURL("https://example.test"), WithHTTPClient(client), WithHeaders(map[string]string{"Authorization": "Bearer configured-key", "X-Credential-Test": "configured"}),
				WithAPIKeyFunc(func(ctx context.Context) (string, error) {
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
				}))
			assert.Zero(t, resolutions)
			prompt := provider.UserText("hi")
			_, err := m.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{prompt}, Headers: map[string]string{"Authorization": "Bearer supplied-key", "X-Credential-Test": "per-call"}})
			if tc.failOn != 1 {
				require.NoError(t, err)
				_, err = aisdk.GenerateText(ctx, m, aisdk.WithModelMessages(prompt), aisdk.WithMaxRetries(2), aisdk.WithHeaders(map[string]string{"Authorization": "Bearer supplied-key", "X-Credential-Test": "per-call"}))
			}
			switch {
			case tc.failOn == 0:
				require.NoError(t, err)
			case tc.cancelLookup && tc.failOn > 1:
				assert.ErrorIs(t, err, context.Canceled)
			default:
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
			assert.Equal(t, tc.requests, requests)
			assert.Equal(t, tc.resolutions, resolutions)
		})
	}
}
