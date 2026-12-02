package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unaryFixture = `{"content":[{"type":"text","text":"hello"},{"type":"text","text":""}],"finishReason":{"unified":"stop","raw":"end_turn"},"usage":{"inputTokens":{"total":2,"noCache":2,"cacheRead":0,"cacheWrite":0},"outputTokens":{"total":1,"text":1,"reasoning":0}}}`

func TestDecodeGenerate_VariantLocalFields(t *testing.T) {
	for _, tc := range []struct {
		name, content, extra string
	}{
		{"text ignores tool fields", `{"type":"text","text":"hello"}`, `"providerExecuted":"not-a-boolean","dynamic":{},"preliminary":true,"isError":true,"result":[],"input":{},"toolName":[]`},
		{"reasoning ignores text-unrelated fields", `{"type":"reasoning","text":"thought"}`, `"dynamic":"not-a-boolean","input":{},"mediaType":false`},
		{"call ignores result fields", `{"type":"tool-call","toolCallId":"call","toolName":"echo","input":"{}"}`, `"result":false,"preliminary":{},"isError":[]`},
		{"result ignores call fields", `{"type":"tool-result","toolCallId":"call","toolName":"echo","result":false}`, `"input":{},"providerExecuted":"not-a-boolean","text":[]`},
		{"null call markers normalize", `{"type":"tool-call","toolCallId":"call","toolName":"echo","input":"{}"}`, `"dynamic":null,"providerExecuted":null`},
		{"null result markers normalize", `{"type":"tool-result","toolCallId":"call","toolName":"echo","result":0}`, `"dynamic":null,"preliminary":null,"isError":null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decode := func(content string) *provider.GenerateResult {
				result, err := decodeGenerate([]byte(`{"content":[` + content + `],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`))
				require.NoError(t, err)
				return result
			}
			want := decode(tc.content)
			got := decode(strings.TrimSuffix(tc.content, "}") + "," + tc.extra + "}")
			assert.Equal(t, want, got)
		})
	}
}

func TestDecodeGenerate_FunctionCalls(t *testing.T) {
	for _, input := range []string{"", "{}", "{\"city\":\"Rio\"}"} {
		encoded, err := json.Marshal(input)
		require.NoError(t, err)
		body := `{"content":[{"type":"text","text":""},{"type":"tool-call","toolCallId":"call","toolName":"weather","input":` + string(encoded) + `}],"finishReason":{"unified":"tool-calls"},"usage":{"inputTokens":{},"outputTokens":{}}}`
		result, err := decodeGenerate([]byte(body))
		require.NoError(t, err)
		require.Len(t, result.Content, 2)
		assert.Equal(t, input, string(result.Content[1].Input))
		assert.Equal(t, "call", result.Content[1].ToolCallID)
		for _, marker := range []string{"providerExecuted", "dynamic"} {
			marked := strings.Replace(body, `"toolName":"weather"`, `"toolName":"weather","`+marker+`":true`, 1)
			result, err := decodeGenerate([]byte(marked))
			require.NoError(t, err)
			if marker == "providerExecuted" {
				assert.True(t, result.Content[1].ProviderExecuted)
			} else {
				assert.Equal(t, boolPointer(true), result.Content[1].Dynamic)
			}
		}
	}
}

func TestDecodeGenerate_ProviderToolResults(t *testing.T) {
	for _, tc := range []struct {
		name        string
		result      string
		isError     bool
		preliminary bool
	}{
		{name: "empty object", result: `{}`},
		{name: "zero", result: `0`},
		{name: "false", result: `false`},
		{name: "empty string and error", result: `""`, isError: true},
		{name: "preliminary", result: `[]`, preliminary: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"content":[{"type":"tool-call","toolCallId":"call","toolName":"echo","input":"{}","providerExecuted":true,"dynamic":true,"providerMetadata":{"anthropic":{"type":"mcp-tool-use","serverName":"echo","private":"discard"}}},{"type":"tool-result","toolCallId":"call","toolName":"echo","result":` + tc.result + `,"isError":` + strconv.FormatBool(tc.isError) + `,"preliminary":` + strconv.FormatBool(tc.preliminary) + `,"providerMetadata":{"anthropic":{"type":"mcp-tool-use","serverName":"echo","private":"discard"}}}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`
			decoded, err := decodeGenerate([]byte(body))
			require.NoError(t, err)
			require.Len(t, decoded.Content, 2)
			assert.True(t, decoded.Content[0].ProviderExecuted)
			assert.Equal(t, boolPointer(true), decoded.Content[0].Dynamic)
			assert.JSONEq(t, `{"type":"mcp-tool-use","serverName":"echo","private":"discard"}`, string(decoded.Content[0].ProviderMetadata["anthropic"]))
			assert.Len(t, decoded.Content[0].ProviderMetadata, 1)
			assert.JSONEq(t, tc.result, string(decoded.Content[1].Result))
			assert.Equal(t, tc.isError, decoded.Content[1].IsError)
			assert.Equal(t, boolPointer(tc.preliminary), decoded.Content[1].Preliminary)
			assert.Equal(t, decoded.Content[0].ProviderMetadata, decoded.Content[1].ProviderMetadata)
		})
	}
	for _, result := range []string{`null`, ``, `{"bad":`} {
		body := `{"content":[{"type":"tool-result","toolCallId":"call","toolName":"echo","result":` + result + `}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`
		_, err := decodeGenerate([]byte(body))
		require.Error(t, err)
	}
}

func TestDecodeGenerate_ToolCallerMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, namespace, want string
	}{
		{"anthropic 20250825", `{"anthropic":{"caller":{"type":"code_execution_20250825","toolId":"srv-1","private":"discard"}}}`, "anthropic", `{"caller":{"type":"code_execution_20250825","toolId":"srv-1","private":"discard"}}`},
		{"anthropic 20260120", `{"anthropic":{"caller":{"type":"code_execution_20260120","toolId":"srv-2"}}}`, "anthropic", `{"caller":{"type":"code_execution_20260120","toolId":"srv-2"}}`},
		{"azure program", `{"azure":{"caller":{"type":"program","callerId":"parent"}}}`, "azure", `{"caller":{"type":"program","callerId":"parent"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"content":[{"type":"tool-call","toolCallId":"call","toolName":"search","input":"{}","providerMetadata":` + tc.metadata + `}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`
			result, err := decodeGenerate([]byte(body))
			require.NoError(t, err)
			require.Len(t, result.Content, 1)
			assert.JSONEq(t, tc.want, string(result.Content[0].ProviderMetadata[tc.namespace]))
		})
	}
}

func TestDecodeGenerate_TextMetadataIsOpaque(t *testing.T) {
	body := `{"content":[{"type":"text","text":"hello","providerMetadata":{"private":{"token":"secret"}}}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`
	result, err := decodeGenerate([]byte(body))
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	assert.Equal(t, "hello", result.Content[0].Text)
	assert.JSONEq(t, `{"token":"secret"}`, string(result.Content[0].ProviderMetadata["private"]))
}

func TestDecodeGenerate_ToolMetadataAndMarkerValidation(t *testing.T) {
	body := `{"content":[{"type":"tool-call","toolCallId":"call","toolName":"search","input":"{}","providerMetadata":{"openai":{"itemId":"item-1","namespace":"tools","caller":{"type":"program","callerId":"parent"},"secret":"discard"},"private":{"url":"hidden"}}},{"type":"tool-result","toolCallId":"call","toolName":"search","result":false,"providerMetadata":{"openai":{"itemId":"output-1"}}}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`
	decoded, err := decodeGenerate([]byte(body))
	require.NoError(t, err)
	assert.JSONEq(t, `{"itemId":"item-1","namespace":"tools","caller":{"type":"program","callerId":"parent"},"secret":"discard"}`, string(decoded.Content[0].ProviderMetadata["openai"]))
	assert.JSONEq(t, `{"url":"hidden"}`, string(decoded.Content[0].ProviderMetadata["private"]))
	assert.JSONEq(t, `{"itemId":"output-1"}`, string(decoded.Content[1].ProviderMetadata["openai"]))
	for _, value := range []string{
		`{"providerExecuted":"true"}`, `{"dynamic":"false"}`,
		`{"providerMetadata":null}`, `{"providerMetadata":[]}`,
		`{"providerMetadata":{"anthropic":null}}`, `{"providerMetadata":{"future":[]}}`,
	} {
		content := `{"type":"tool-call","toolCallId":"call","toolName":"search","input":"{}",` + strings.TrimPrefix(value, "{")
		_, err := decodeGenerate([]byte(`{"content":[` + content + `],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`))
		require.Error(t, err, value)
	}
}

func TestDecodeGenerate_FunctionCallRequiredFields(t *testing.T) {
	for _, content := range []string{
		`{"type":"tool-call","toolName":"f","input":""}`,
		`{"type":"tool-call","toolCallId":"a","input":""}`,
		`{"type":"tool-call","toolCallId":"a","toolName":"f"}`,
		`{"type":"tool-call","toolCallId":"a","toolName":"f","input":null}`,
		`{"type":"tool-call","toolCallId":"a","toolName":"f","input":{}}`,
	} {
		body := `{"content":[` + content + `],"finishReason":{"unified":"tool-calls"},"usage":{"inputTokens":{},"outputTokens":{}}}`
		_, err := decodeGenerate([]byte(body))
		require.Error(t, err)
	}
}

func TestModel_InvalidProviderToolDoesNotSendRequest(t *testing.T) {
	var calls atomic.Int32
	p := testProvider(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	m, err := p.LanguageModel("assistant")
	require.NoError(t, err)
	options := provider.CallOptions{Tools: []provider.Tool{{Type: provider.ToolTypeProvider, ID: "anthropic.web_search", Name: "search", ProviderOptions: provider.ProviderOptions{}}}}
	_, err = m.DoGenerate(context.Background(), options)
	require.Error(t, err)
	_, err = m.DoStream(context.Background(), options)
	require.Error(t, err)
	assert.Zero(t, calls.Load())
}

func TestModel_GenerateRequestAndNormalization(t *testing.T) {
	var calls atomic.Int32
	p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/api/v1/aisdk/language-model", r.URL.Path)
		for key, want := range map[string]string{"Content-Type": "application/json", "Accept": "application/json", "X-Access-Token": "access-token", "Ai-Language-Model-Id": "assistant", "Ai-Language-Model-Specification-Version": "4", "Ai-Language-Model-Streaming": "false", "X-Custom": "call"} {
			assert.Equal(t, []string{want}, r.Header.Values(key), key)
		}
		assert.Empty(t, r.Header.Values("X-Grafana-Id"))
		var body map[string]json.RawMessage
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.JSONEq(t, `[]`, string(body["prompt"]))
		assert.JSONEq(t, `0`, string(body["maxOutputTokens"]))
		var headers map[string]string
		require.NoError(t, json.Unmarshal(body["headers"], &headers))
		assert.Equal(t, "call", headers["x-custom"])
		assert.NotContains(t, headers, "X-Access-Token")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Server", "actual")
		w.Header().Add("X-Multi", "one")
		w.Header().Add("X-Multi", "two")
		_, _ = io.WriteString(w, strings.TrimSuffix(unaryFixture, "}")+`,"warnings":[{"type":"other","message":"private-warning"}],"request":{"body":"private-request"},"response":{"modelId":"private-backend","id":"private-id","headers":{"X-Server":"fake"}},"providerMetadata":{"private":{"value":"application-data"}}}`)
	})
	p.headers.Set("X-Custom", "configured")
	p.headers.Set("Ai-Language-Model-Id", "configured-model")
	m, err := p.LanguageModel("assistant")
	require.NoError(t, err)
	zero := 0
	result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}, MaxOutputTokens: &zero, Headers: map[string]string{"x-custom": "call", "ai-language-model-id": "evil-model", "accept": "evil-accept", "content-type": "evil-type", "ai-language-model-streaming": "true", "ai-language-model-specification-version": "3"}})
	require.NoError(t, err)
	require.Len(t, result.Content, 2)
	assert.Equal(t, "hello", result.Content[0].Text)
	assert.Empty(t, result.Content[1].Text)
	assert.Equal(t, provider.FinishReasonStop, result.FinishReason.Unified)
	assert.Equal(t, "end_turn", result.FinishReason.Raw)
	assert.Equal(t, 2, *result.Usage.InputTokens.Total)
	require.NotNil(t, result.Warnings)
	assert.Equal(t, []provider.Warning{{Type: provider.WarnOther, Message: "private-warning"}}, result.Warnings)
	assert.JSONEq(t, `{"value":"application-data"}`, string(result.ProviderMetadata["private"]))
	require.NotNil(t, result.Request)
	assert.Contains(t, string(result.Request.Body), "maxOutputTokens")
	assert.NotContains(t, string(result.Request.Body), "private-request")
	require.NotNil(t, result.Response)
	assert.Equal(t, "actual", result.Response.Headers["X-Server"])
	assert.Equal(t, "one, two", result.Response.Headers["X-Multi"])
	assert.Empty(t, result.Response.ModelID)
	assert.Empty(t, result.Response.ID)
	assert.Equal(t, int32(1), calls.Load())
}

func TestModel_UnaryRawUsage(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "absent"},
		{name: "empty", raw: `{}`, want: `{}`},
		{name: "native", raw: `{"input_tokens":32,"service_tier":"standard","nested":[1,true]}`, want: `{"input_tokens":32,"service_tier":"standard","nested":[1,true]}`},
		{name: "valid surrogate", raw: `{"nested":{"\ud83d\ude00":1}}`, want: `{"nested":{"😀":1}}`},
		{name: "lone high key", raw: `{"nested":{"\ud800":"private"}}`, want: `{"nested":{"\ud800":"private"}}`},
		{name: "lone low nested", raw: `{"nested":["\udc00"]}`, want: `{"nested":["\udc00"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := unaryFixture
			if tc.raw != "" {
				body = strings.Replace(body, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":`+tc.raw, 1)
			}
			p := testProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			})
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(context.Background(), provider.CallOptions{})
			require.NoError(t, err)
			assert.Equal(t, 2, *result.Usage.InputTokens.Total)
			if tc.want == "" {
				assert.Nil(t, result.Usage.Raw)
			} else {
				assert.JSONEq(t, tc.want, string(result.Usage.Raw))
				if strings.Contains(tc.name, "lone") {
					assert.Equal(t, tc.raw, string(result.Usage.Raw))
				}
			}
		})
	}
}

const formerRawUsageCap = 1 << 20

func TestModel_UnaryRawUsageSize(t *testing.T) {
	for _, tc := range []struct {
		name     string
		raw      string
		wantSize int
	}{
		{name: "at former cap", raw: `{"large":"` + strings.Repeat("x", formerRawUsageCap-len(`{"large":""}`)) + `"}`, wantSize: formerRawUsageCap},
		{name: "above former cap", raw: `{"large":"` + strings.Repeat("x", formerRawUsageCap+1-len(`{"large":""}`)) + `"}`, wantSize: formerRawUsageCap + 1},
		{name: "whitespace exact", raw: strings.Repeat(" ", formerRawUsageCap-2) + `{}`, wantSize: 2},
		{name: "leading whitespace", raw: strings.Repeat(" ", formerRawUsageCap-1) + `{}`, wantSize: 2},
		{name: "trailing whitespace", raw: `{}` + strings.Repeat(" ", formerRawUsageCap-1), wantSize: 2},
		{name: "interior whitespace", raw: `{"x":` + strings.Repeat(" ", formerRawUsageCap) + `0}`, wantSize: len(`{"x":0}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":`+tc.raw, 1)
			p := testProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			})
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(context.Background(), provider.CallOptions{})
			require.NoError(t, err)
			assert.Len(t, result.Usage.Raw, tc.wantSize)
			assert.JSONEq(t, tc.raw, string(result.Usage.Raw))
		})
	}
}

func TestModel_UnaryFailures(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"missing content", `{"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`},
		{"null content", strings.Replace(unaryFixture, `[{"type":"text","text":"hello"},{"type":"text","text":""}]`, `null`, 1)},
		{"unknown family", strings.Replace(unaryFixture, `"type":"text"`, `"type":"file"`, 1)},
		{"custom missing kind", strings.Replace(unaryFixture, `{"type":"text","text":""}`, `{"type":"custom"}`, 1)},
		{"custom null kind", strings.Replace(unaryFixture, `{"type":"text","text":""}`, `{"type":"custom","kind":null}`, 1)},
		{"custom non-string kind", strings.Replace(unaryFixture, `{"type":"text","text":""}`, `{"type":"custom","kind":7}`, 1)},
		{"custom malformed metadata", strings.Replace(unaryFixture, `{"type":"text","text":""}`, `{"type":"custom","kind":"x.y","providerMetadata":{"x":null}}`, 1)},
		{"null discriminator", strings.Replace(unaryFixture, `"type":"text"`, `"type":null`, 1)},
		{"missing text", strings.Replace(unaryFixture, `,"text":"hello"`, "", 1)},
		{"null text", strings.Replace(unaryFixture, `"text":"hello"`, `"text":null`, 1)},
		{"unknown finish", strings.Replace(unaryFixture, `"unified":"stop"`, `"unified":"unknown"`, 1)},
		{"unknown warning", strings.TrimSuffix(unaryFixture, "}") + `,"warnings":[{"type":"unknown","message":"invalid"}]}`},
		{"missing warning message", strings.TrimSuffix(unaryFixture, "}") + `,"warnings":[{"type":"other"}]}`},
		{"malformed warning message", strings.TrimSuffix(unaryFixture, "}") + `,"warnings":[{"type":"other","message":{}}]}`},
		{"missing warning feature", strings.TrimSuffix(unaryFixture, "}") + `,"warnings":[{"type":"unsupported"}]}`},
		{"missing deprecated setting", strings.TrimSuffix(unaryFixture, "}") + `,"warnings":[{"type":"deprecated","message":"invalid"}]}`},
		{"null finish", strings.Replace(unaryFixture, `{"unified":"stop","raw":"end_turn"}`, `null`, 1)},
		{"negative usage", strings.Replace(unaryFixture, `"total":2`, `"total":-1`, 1)},
		{"null usage", strings.Replace(unaryFixture, `"total":2`, `"total":null`, 1)},
		{"unsafe usage", strings.Replace(unaryFixture, `"total":2`, `"total":9007199254740992`, 1)},
		{"fractional usage", strings.Replace(unaryFixture, `"total":2`, `"total":0.5`, 1)},
		{"missing usage side", strings.Replace(unaryFixture, `"outputTokens"`, `"missing"`, 1)},
		{"null raw", strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":null`, 1)},
		{"array raw", strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":[]`, 1)},
		{"scalar raw", strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":1`, 1)},
		{"invalid UTF-8 raw", strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":{"nested":"`+string([]byte{0xff})+`"}`, 1)},
		{"malformed raw", strings.Replace(unaryFixture, `"outputTokens":{"total":1,"text":1,"reasoning":0}`, `"outputTokens":{"total":1,"text":1,"reasoning":0},"raw":{"private":`, 1)},
		{"trailing", unaryFixture + `{}`},
		{"malformed", `{"content":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			})
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})
			require.Error(t, err)
			assert.Nil(t, result)
			var api *provider.APICallError
			require.ErrorAs(t, err, &api)
			assert.False(t, api.IsRetryable)
			assert.NotContains(t, err.Error(), "private")
		})
	}
}

type observedResponseBody struct {
	io.ReadCloser
	closed bool
}

func (b *observedResponseBody) Close() error {
	b.closed = true
	return b.ReadCloser.Close()
}

func TestModel_PostHeaderTransportFailure(t *testing.T) {
	var calls atomic.Int32
	const privateBody = `{"private":"sensitive-value"`
	p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "4096")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, privateBody)
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijacking response: %v", err)
			return
		}
		_ = conn.Close()
	})
	var body *observedResponseBody
	p.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err == nil {
			body = &observedResponseBody{ReadCloser: resp.Body}
			resp.Body = body
		}
		return resp, err
	})
	m, err := p.LanguageModel("assistant")
	require.NoError(t, err)
	result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})
	require.Error(t, err)
	assert.Nil(t, result)
	var api *provider.APICallError
	require.ErrorAs(t, err, &api)
	assert.Equal(t, http.StatusOK, api.StatusCode)
	assert.True(t, api.IsRetryable)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.NotContains(t, err.Error(), privateBody)
	assert.NotContains(t, err.Error(), "sensitive-value")
	assert.Less(t, len(api.Message), 100)
	require.NotNil(t, body)
	assert.True(t, body.closed)
	assert.Equal(t, int32(1), calls.Load())

	t.Run("non-EOF body read failure", func(t *testing.T) {
		cause := errors.New("private socket reset")
		body := &trackedBody{Reader: &partialReadError{data: []byte(`{"partial":`), err: cause}}
		var calls atomic.Int32
		p, err := NewWithAccessToken(AccessTokenConfig{
			AccessToken: "token", BaseURL: "https://example.test",
			HTTPClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: req}, nil
			})},
		})
		require.NoError(t, err)
		m, err := p.LanguageModel("assistant")
		require.NoError(t, err)
		result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})
		require.Error(t, err)
		assert.Nil(t, result)
		var api *provider.APICallError
		require.ErrorAs(t, err, &api)
		assert.Equal(t, http.StatusOK, api.StatusCode)
		assert.True(t, api.IsRetryable)
		assert.ErrorIs(t, err, cause)
		assert.NotContains(t, err.Error(), "private socket reset")
		assert.Less(t, len(api.Message), 100)
		assert.True(t, body.closed)
		assert.Equal(t, int32(1), calls.Load())
	})
}

type partialReadError struct {
	data   []byte
	err    error
	onRead func()
}

func (r *partialReadError) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = nil
	if r.onRead != nil {
		r.onRead()
	}
	return n, r.err
}

func TestModel_UnaryProtocolFailures(t *testing.T) {
	for _, tc := range []struct {
		name, media, body string
		limit             int64
	}{
		{name: "wrong media", media: "text/html", body: `{"private":"sensitive-value"}`},
		{name: "malformed JSON", media: "application/json", body: `{"private":"sensitive-value"`},
		{name: "invalid schema", media: "application/json", body: `{"private":"sensitive-value"}`},
		{name: "byte limit", media: "application/json", body: `{"private":"sensitive-value"}`, limit: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", tc.media)
				_, _ = io.WriteString(w, tc.body)
			})
			if tc.limit != 0 {
				p.bufferedReadLimit = tc.limit
			}
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})
			require.Error(t, err)
			assert.Nil(t, result)
			var api *provider.APICallError
			require.ErrorAs(t, err, &api)
			assert.False(t, api.IsRetryable)
			assert.Equal(t, http.StatusOK, api.StatusCode)
			assert.Empty(t, api.ResponseBody)
			assert.NotContains(t, err.Error(), "sensitive-value")
			assert.Less(t, len(api.Message), 100)
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestModel_UnaryReadPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name             string
		cancelDuringRead bool
	}{
		{name: "limit before transport"},
		{name: "cancellation before limit", cancelDuringRead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reader := &partialReadError{data: []byte("private"), err: io.ErrUnexpectedEOF}
			if tc.cancelDuringRead {
				reader.onRead = cancel
			}
			body := &trackedBody{Reader: reader}
			var calls atomic.Int32
			p, err := NewWithAccessToken(AccessTokenConfig{
				AccessToken: "token", BaseURL: "https://example.test",
				HTTPClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls.Add(1)
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: req}, nil
				})},
			})
			require.NoError(t, err)
			p.bufferedReadLimit = 4
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{}})
			require.Error(t, err)
			assert.Nil(t, result)
			var api *provider.APICallError
			require.ErrorAs(t, err, &api)
			assert.Equal(t, http.StatusOK, api.StatusCode)
			assert.False(t, api.IsRetryable)
			if tc.cancelDuringRead {
				assert.ErrorIs(t, err, context.Canceled)
			} else {
				assert.ErrorContains(t, errors.Unwrap(api), "response byte limit exceeded")
			}
			assert.NotErrorIs(t, err, io.ErrUnexpectedEOF)
			assert.NotContains(t, err.Error(), "private")
			assert.True(t, body.closed)
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestModel_UnaryReadCancellation(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		name := "cancel"
		if deadline {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			started := make(chan struct{})
			p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done()
			})
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			var ctx context.Context
			var cancel context.CancelFunc
			expected := context.Canceled
			if deadline {
				ctx, cancel = context.WithTimeout(context.Background(), time.Second)
				expected = context.DeadlineExceeded
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}
			defer cancel()
			done := make(chan error, 1)
			go func() {
				result, err := m.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{}})
				if result != nil {
					done <- errors.New("grafana: canceled unary call returned a result")
					return
				}
				done <- err
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("unary response headers were not sent")
			}
			if !deadline {
				cancel()
			}
			select {
			case err := <-done:
				require.ErrorIs(t, err, expected)
				var api *provider.APICallError
				if errors.As(err, &api) {
					assert.False(t, api.IsRetryable)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("canceled unary read did not finish")
			}
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestModel_UnaryBoundsAndTransport(t *testing.T) {
	for _, delta := range []int64{0, -1} {
		t.Run(string(rune('a'-delta)), func(t *testing.T) {
			p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, unaryFixture)
			})
			p.bufferedReadLimit = int64(len(unaryFixture)) + delta
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)
			result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})
			if delta == 0 {
				require.NoError(t, err)
				assert.NotNil(t, result)
			} else {
				require.Error(t, err)
				assert.Nil(t, result)
			}
		})
	}
	t.Run("transport error", func(t *testing.T) {
		cause := errors.New("private transport detail")
		p, err := NewWithAccessToken(AccessTokenConfig{AccessToken: "token", BaseURL: "https://example.test", HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, cause })}})
		require.NoError(t, err)
		m, err := p.LanguageModel("assistant")
		require.NoError(t, err)
		_, err = m.DoGenerate(context.Background(), provider.CallOptions{})
		require.Error(t, err)
		assert.ErrorIs(t, err, cause)
		assert.NotContains(t, err.Error(), "private transport detail")
		var api *provider.APICallError
		require.ErrorAs(t, err, &api)
		assert.True(t, api.IsRetryable)
	})
}

func TestModel_BYOKProjection(t *testing.T) {
	const gatewayOptions = `{"byok":{"anthropic":[{"apiKey":"dummy-anthropic","baseURL":"https://approved.example/anthropic"}],"openai":[{"apiKey":"dummy-openai-first","baseURL":"https://approved.example/v1","organization":"org-customer","project":"proj-customer"},{"apiKey":"dummy-openai-second"}]}}`
	const expected = `{"prompt":[],"providerOptions":{"gateway":` + gatewayOptions + `,"openai":{"store":false}}}`
	for _, streaming := range []bool{false, true} {
		t.Run(strconv.FormatBool(streaming), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/api/v1/aisdk/language-model", r.URL.Path)
				assert.Equal(t, []string{"Bearer glsa_dummy"}, r.Header.Values("Authorization"))
				assert.Equal(t, "openai/model-not-in-catalog", r.Header.Get("Ai-Language-Model-Id"))
				assert.Equal(t, strconv.FormatBool(streaming), r.Header.Get("Ai-Language-Model-Streaming"))
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				assert.JSONEq(t, expected, string(body))
				assert.NotContains(t, string(body), "glsa_dummy")
				if streaming {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"type\":\"stream-start\"}\n\ndata: [DONE]\n\n")
				} else {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, unaryFixture)
				}
			}))
			t.Cleanup(srv.Close)
			p, err := NewWithServiceAccountToken(ServiceAccountConfig{Token: "glsa_dummy", BaseURL: srv.URL + "/api/v1/aisdk"})
			require.NoError(t, err)
			model, err := p.LanguageModel("openai/model-not-in-catalog")
			require.NoError(t, err)
			opts := provider.CallOptions{Prompt: []provider.Message{}, ProviderOptions: provider.ProviderOptions{
				"gateway": provider.RawProviderOption{Raw: json.RawMessage(gatewayOptions)},
				"openai":  provider.RawProviderOption{Raw: json.RawMessage(`{"store":false}`)},
			}}
			var requestBody []byte
			if streaming {
				result, err := model.DoStream(context.Background(), opts)
				require.NoError(t, err)
				for range result.Stream {
				}
				require.NotNil(t, result.Request)
				requestBody = result.Request.Body
			} else {
				result, err := model.DoGenerate(context.Background(), opts)
				require.NoError(t, err)
				require.NotNil(t, result.Request)
				requestBody = result.Request.Body
			}
			assert.JSONEq(t, expected, string(requestBody))
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestModel_UnaryCustomContent(t *testing.T) {
	for _, tc := range []struct {
		name, custom string
		wantKind     string
		wantMetadata map[string]string
	}{
		{"opaque metadata", `{"type":"custom","kind":"openai.compaction","providerMetadata":{"openai":{"itemId":"cmp_1","encryptedContent":"ENC","nested":{"zero":0,"no":false,"none":null,"empty":""}}}}`, "openai.compaction", map[string]string{"openai": `{"itemId":"cmp_1","encryptedContent":"ENC","nested":{"zero":0,"no":false,"none":null,"empty":""}}`}},
		{"absent metadata", `{"type":"custom","kind":"anthropic.fallback"}`, "anthropic.fallback", nil},
		{"empty metadata", `{"type":"custom","kind":"example.kind","providerMetadata":{}}`, "example.kind", map[string]string{}},
		{"empty kind is accepted", `{"type":"custom","kind":""}`, "", nil},
		{"unrelated fields are ignored", `{"type":"custom","kind":"example.kind","text":7,"toolCallId":[]}`, "example.kind", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(unaryFixture, `{"type":"text","text":""}`, tc.custom, 1)
			p := testProvider(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			})
			m, err := p.LanguageModel("assistant")
			require.NoError(t, err)

			result, err := m.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{}})

			require.NoError(t, err)
			require.Len(t, result.Content, 2)
			assert.Equal(t, provider.ContentText, result.Content[0].Type)
			custom := result.Content[1]
			assert.Equal(t, provider.ContentCustom, custom.Type)
			assert.Equal(t, tc.wantKind, custom.Kind)
			if tc.wantMetadata == nil {
				assert.Nil(t, custom.ProviderMetadata)
				return
			}
			require.NotNil(t, custom.ProviderMetadata)
			require.Len(t, custom.ProviderMetadata, len(tc.wantMetadata))
			for namespace, want := range tc.wantMetadata {
				assert.JSONEq(t, want, string(custom.ProviderMetadata[namespace]))
			}
		})
	}
}

func TestDecodeGenerate_FinishReasons(t *testing.T) {
	for _, reason := range []provider.UnifiedFinishReason{
		provider.FinishReasonStop,
		provider.FinishReasonLength,
		provider.FinishReasonContentFilter,
		provider.FinishReasonToolCalls,
		provider.FinishReasonError,
		provider.FinishReasonInterrupted,
		provider.FinishReasonOther,
	} {
		result, err := decodeGenerate([]byte(`{"content":[],"finishReason":{"unified":"` + string(reason) + `"},"usage":{"inputTokens":{},"outputTokens":{}}}`))
		require.NoError(t, err, reason)
		assert.Equal(t, provider.FinishReason{Unified: reason}, result.FinishReason)
	}
	_, err := decodeGenerate([]byte(`{"content":[],"finishReason":{"unified":"future"},"usage":{"inputTokens":{},"outputTokens":{}}}`))
	require.Error(t, err)
}
