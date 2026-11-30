package openaicompatible

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoGenerate_PromptExtensionEncoding(t *testing.T) {
	type object = map[string]json.RawMessage
	var request struct {
		TopLevel json.RawMessage `json:"topLevel"`
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []object        `json:"tool_calls"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	raw := func(key, data string) provider.RawProviderOption {
		return provider.RawProviderOption{Key: key, Raw: json.RawMessage(data)}
	}
	text := provider.TextPart("")
	text.ProviderOptions = provider.BuildProviderOptions(raw("openaiCompatible", `{"extension":{"mode":"first","mode":"last","n":9007199254740993},"flag":false}`))
	user := provider.NewUserMessage(text, provider.TextPart(""))
	user.ProviderOptions = provider.BuildProviderOptions(raw("openaiCompatible", `{"role":"user-extension"}`))

	tool := provider.ToolCallPart("built-in", "example", json.RawMessage(`{}`))
	tool.ProviderOptions = provider.BuildProviderOptions(
		raw("openaiCompatible", `{"id":"extension-id","extra_content":{"extension":true},"count":9007199254740993}`),
		raw("google", `{"thoughtSignature":"typed-signature"}`),
	)
	unsigned := provider.ToolCallPart("unsigned", "example", json.RawMessage(`{}`))
	unsigned.ProviderOptions = provider.BuildProviderOptions(raw("openaiCompatible", `{"extra_content":{"n":9007199254740993}}`))

	var transformed []byte
	model := New("test-model", WithBaseURL(server.URL), WithProviderName("custom"), WithRequestTransform(func(body map[string]any) (map[string]any, error) {
		var err error
		transformed, err = json.Marshal(body)
		return body, err
	}))
	_, err := model.DoGenerate(context.Background(), provider.CallOptions{
		Prompt:          []provider.Message{user, provider.NewAssistantMessage(tool, unsigned)},
		ProviderOptions: provider.BuildProviderOptions(raw("custom", `{"topLevel":9007199254740993}`)),
	})
	require.NoError(t, err)
	require.Len(t, request.Messages, 2)
	assert.Equal(t, "user-extension", request.Messages[0].Role)

	var parts []object
	require.NoError(t, json.Unmarshal(request.Messages[0].Content, &parts))
	require.Len(t, parts, 2)
	assert.Equal(t, `""`, string(parts[0]["text"]))
	assert.Equal(t, `""`, string(parts[1]["text"]))
	assert.Equal(t, "false", string(parts[0]["flag"]))
	assert.NotContains(t, parts[1], "flag")
	wantExtension := `{"mode":"last","n":9007199254740993}`
	assert.Equal(t, wantExtension, string(parts[0]["extension"]))
	assert.Contains(t, string(transformed), wantExtension)
	assert.Equal(t, 1, bytes.Count(transformed, []byte(`"mode":`)))
	assert.Equal(t, "9007199254740992", string(request.TopLevel))

	assistant := request.Messages[1]
	assert.Equal(t, "null", string(assistant.Content))
	require.Len(t, assistant.ToolCalls, 2)
	assert.Equal(t, `"extension-id"`, string(assistant.ToolCalls[0]["id"]))
	assert.Equal(t, "9007199254740993", string(assistant.ToolCalls[0]["count"]))
	assert.JSONEq(t, `{"google":{"thought_signature":"typed-signature"}}`, string(assistant.ToolCalls[0]["extra_content"]))

	var extraContent object
	require.NoError(t, json.Unmarshal(assistant.ToolCalls[1]["extra_content"], &extraContent))
	assert.Equal(t, "9007199254740993", string(extraContent["n"]))
}
