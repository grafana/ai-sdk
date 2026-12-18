package logger

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVertexBYOKCapture_ProtectsCredentialsWithoutChangingRequestMetadata(t *testing.T) {
	const gateway = `{"byok":{"vertex":[{"project":"visible-project","location":"global","googleCredentials":{"clientEmail":"dummy@example.test","privateKey":"dummy-pem"}}]}}`
	const body = `{"prompt":[{"role":"user","content":"ordinary application text"}],"providerOptions":{"gateway":` + gateway + `}}`
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			handler := newTestHandler()
			request := &provider.RequestMetadata{Body: json.RawMessage(body)}
			model := Wrap(&mockModel{
				generateFunc: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
					return &provider.GenerateResult{Request: request}, nil
				},
				streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					parts := make(chan provider.StreamPart)
					close(parts)
					return &provider.StreamResult{Stream: parts, Request: request}, nil
				},
			}, Options{Logger: slog.New(handler), Capture: CaptureOptions{RequestBody: true, ProviderOptions: true, MaxJSONBytes: 8192}})
			options := provider.CallOptions{ProviderOptions: provider.ProviderOptions{"gateway": provider.RawProviderOption{Raw: json.RawMessage(gateway)}}}
			if mode == "stream" {
				result, err := model.DoStream(t.Context(), options)
				require.NoError(t, err)
				for range result.Stream {
				}
				assert.Equal(t, body, string(result.Request.Body))
			} else {
				result, err := model.DoGenerate(t.Context(), options)
				require.NoError(t, err)
				assert.Equal(t, body, string(result.Request.Body))
			}
			captured := handler.JSON(t)
			assert.Contains(t, captured, `"googleCredentials":"[REDACTED]"`)
			assert.Contains(t, captured, "visible-project")
			assert.NotContains(t, captured, "dummy@example.test")
			assert.NotContains(t, captured, "dummy-pem")
		})
	}
}
