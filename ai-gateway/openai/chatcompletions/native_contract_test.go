package chatcompletions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeContract_Regression(t *testing.T) {
	t.Run("native identity and warnings", func(t *testing.T) {
		result := textResult()
		result.Response = &provider.GenerateResponse{ResponseMetadata: provider.ResponseMetadata{ID: "native-id", ModelID: "native-model", Timestamp: time.Unix(123, 0)}}
		result.Warnings = []provider.Warning{{Type: provider.WarnUnsupported, Feature: "seed", Details: "ignored"}}
		h := testHandler(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return result, nil }})
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("POST", Path, strings.NewReader(basic))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rr, req)
		require.Equal(t, 200, rr.Code, rr.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
		assert.Equal(t, "native-id", body["id"])
		assert.Equal(t, "native-model", body["model"])
		assert.EqualValues(t, 123, body["created"])
		require.Contains(t, body, "grafana")
	})
}

func TestNativeContract_Defaults(t *testing.T) {
	for _, tc := range []struct {
		backend   execution.TargetType
		namespace string
		want      string
	}{
		{execution.TargetOpenAI, "", `{"openai":{"store":false,"strictJsonSchema":false,"parallelToolCalls":false}}`},
		{execution.TargetOpenAICompatible, "custom-vendor", `{"customVendor":{"store":false,"strictJsonSchema":false,"parallel_tool_calls":false}}`},
		{execution.TargetOpenAICompatible, "", `{"openaiCompatible":{"store":false,"strictJsonSchema":false,"parallel_tool_calls":false}}`},
		{execution.TargetOpenAICompatible, "openai", `{"openai":{"store":false,"strictJsonSchema":false,"parallel_tool_calls":false}}`},
		{execution.TargetAnthropic, "", `{"anthropic":{"disableParallelToolUse":true}}`},
	} {
		t.Run(string(tc.backend)+tc.namespace, func(t *testing.T) {
			r := requestWith(t, `,"parallel_tool_calls":false`)
			target := execution.Target{Type: tc.backend, ProviderName: tc.namespace}
			options, err := chatTranslator(r)(target, r.options)
			require.NoError(t, err)
			encoded, err := json.Marshal(options.ProviderOptions)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(encoded))
			assert.Nil(t, r.options.ProviderOptions)
		})
	}
	t.Run("unknown native target", func(t *testing.T) {
		r := requestWith(t, "")
		_, err := chatTranslator(r)(execution.Target{Type: "unknown"}, r.options)
		require.ErrorIs(t, err, execution.ErrTranslation)
	})
}

func TestHandler_CompatibleProviderNameRaisesNoWarning(t *testing.T) {
	for _, name := range []string{"", "vendor", "custom-vendor", "vendor.chat", "my_vendor"} {
		t.Run(name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
			}))
			t.Cleanup(backend.Close)
			model := openaicompatible.New("test", openaicompatible.WithBaseURL(backend.URL), openaicompatible.WithProviderName(name))
			target := execution.Target{Type: execution.TargetOpenAICompatible, ProviderName: model.Provider()}
			c, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: "canonical", Aliases: []string{"alias"}}, Model: execution.Translate(model, target)}})
			require.NoError(t, err)
			runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
			require.NoError(t, err)
			h, err := New(runtime)
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(basic))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), "deprecated")
			assert.NotContains(t, w.Body.String(), "warnings")
		})
	}
}
