package anthropic

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestModel_RequestControls(t *testing.T) {
	const replayDisabled = "sending reasoning content is disabled for this model"
	signed := provider.ReasoningPart("thinking")
	signed.ProviderOptions = makeProviderOpts(`{"signature":"sig"}`)
	redacted := provider.ReasoningPart("")
	redacted.ProviderOptions = makeProviderOpts(`{"redactedData":"encrypted"}`)
	prompt := []provider.Message{
		provider.UserText("before"),
		provider.NewAssistantMessage(signed, redacted, provider.TextPart("answer")),
		provider.UserText("after"),
		provider.NewAssistantMessage(signed),
		provider.UserText("again"),
	}
	const reasoningRetained = `[
		{"role":"user","content":[{"type":"text","text":"before"}]},
		{"role":"assistant","content":[{"type":"thinking","signature":"sig","thinking":"thinking"},{"type":"redacted_thinking","data":"encrypted"},{"type":"text","text":"answer"}]},
		{"role":"user","content":[{"type":"text","text":"after"}]},
		{"role":"assistant","content":[{"type":"thinking","signature":"sig","thinking":"thinking"}]},
		{"role":"user","content":[{"type":"text","text":"again"}]}
	]`
	const reasoningSuppressed = `[
		{"role":"user","content":[{"type":"text","text":"before"}]},
		{"role":"assistant","content":[{"type":"text","text":"answer"}]},
		{"role":"user","content":[{"type":"text","text":"after"}]},
		{"role":"user","content":[{"type":"text","text":"again"}]}
	]`
	cases := []struct {
		name       string
		opts       provider.ProviderOptions
		want       map[string]string
		compatible string
		suppressed bool
		betas      []string
		err        string
	}{
		{name: "omitted"},
		{
			name: "typed fast and replay disabled",
			opts: provider.BuildProviderOptions(AnthropicOptions{
				CacheControl:  &CacheControlType{Type: "ephemeral", TTL: "1h"},
				Metadata:      &RequestMetadata{UserID: new("opaque")},
				Speed:         new(InferenceSpeedFast),
				ServiceTier:   new(ServiceTierStandardOnly),
				InferenceGeo:  new(InferenceGeoUS),
				SendReasoning: new(false),
				Thinking: &ThinkingConfig{
					Type:         ThinkingAdaptive,
					Display:      ThinkingDisplayUpdates,
					BlockBinding: &ThinkingBlockBinding{PrefixMismatchBehavior: ThinkingPrefixMismatchDropBlock},
				},
				Betas: []string{"fast-mode-2026-02-01", "thinking-binding-controls-2026-08-01", "thinking-display-updates-2026-08-18"},
			}),
			want: map[string]string{
				"cache_control": `{"type":"ephemeral","ttl":"1h"}`,
				"metadata":      `{"user_id":"opaque"}`,
				"speed":         `"fast"`,
				"service_tier":  `"standard_only"`,
				"inference_geo": `"us"`,
				"thinking":      `{"type":"adaptive","display":"updates","block_binding":{"prefix_mismatch_behavior":"drop_block"}}`,
			},
			suppressed: true,
			betas:      []string{"fast-mode-2026-02-01", "thinking-binding-controls-2026-08-01", "thinking-display-updates-2026-08-18"},
		},
		{
			name: "raw standard binding-only and explicit replay",
			opts: makeProviderOpts(`{"cacheControl":{"type":"ephemeral"},"metadata":{"userId":""},"speed":"standard","serviceTier":"auto","inferenceGeo":"global","sendReasoning":true,"thinking":{"blockBinding":{"prefixMismatchBehavior":"error"}}}`),
			want: map[string]string{
				"cache_control": `{"type":"ephemeral"}`,
				"metadata":      `{"user_id":""}`,
				"speed":         `"standard"`,
				"service_tier":  `"auto"`,
				"inference_geo": `"global"`,
				"thinking":      `{"block_binding":{"prefix_mismatch_behavior":"error"}}`,
			},
			betas: []string{"thinking-binding-controls-2026-08-01"},
		},
		{
			name:  "binding-only ignores fields for other thinking modes",
			opts:  makeProviderOpts(`{"thinking":{"blockBinding":{"prefixMismatchBehavior":"error"},"display":false,"budgetTokens":"ignored"}}`),
			want:  map[string]string{"thinking": `{"block_binding":{"prefix_mismatch_behavior":"error"}}`},
			betas: []string{"thinking-binding-controls-2026-08-01"},
		},
		{
			name: "disabled thinking ignores inactive binding",
			opts: makeProviderOpts(`{"thinking":{"type":"disabled","blockBinding":"ignored"}}`),
			want: map[string]string{"thinking": `{"type":"disabled"}`},
		},
		{name: "empty metadata", opts: makeProviderOpts(`{"metadata":{}}`)},
		{name: "incompatible standard", opts: makeProviderOpts(`{"serviceTier":"standard"}`), compatible: "standard"},
		{name: "incompatible priority", opts: makeProviderOpts(`{"serviceTier":"priority"}`), compatible: "priority"},
		{name: "invalid speed", opts: provider.BuildProviderOptions(AnthropicOptions{Speed: new(InferenceSpeed("slow"))}), err: "invalid speed"},
		{name: "empty speed", opts: makeProviderOpts(`{"speed":""}`), err: "invalid speed"},
		{name: "null speed", opts: makeProviderOpts(`{"speed":null}`), err: "speed"},
		{name: "invalid service tier", opts: makeProviderOpts(`{"serviceTier":"batch"}`), err: "invalid serviceTier"},
		{name: "invalid inference geography", opts: makeProviderOpts(`{"inferenceGeo":"eu"}`), err: "invalid inferenceGeo"},
		{name: "empty cache control", opts: makeProviderOpts(`{"cacheControl":{}}`), err: "cacheControl.type"},
		{name: "invalid cache TTL", opts: makeProviderOpts(`{"cacheControl":{"type":"ephemeral","ttl":"2h"}}`), err: "invalid cacheControl.ttl"},
		{name: "empty cache TTL", opts: makeProviderOpts(`{"cacheControl":{"type":"ephemeral","ttl":""}}`), err: "cacheControl.ttl"},
		{name: "null cache TTL", opts: makeProviderOpts(`{"cacheControl":{"type":"ephemeral","ttl":null}}`), err: "cacheControl.ttl"},
		{name: "invalid user ID", opts: makeProviderOpts(`{"metadata":{"userId":4}}`), err: "userId"},
		{name: "null metadata", opts: makeProviderOpts(`{"metadata":null}`), err: "metadata"},
		{name: "null user ID", opts: makeProviderOpts(`{"metadata":{"userId":null}}`), err: "metadata.userId"},
		{name: "invalid reasoning replay", opts: makeProviderOpts(`{"sendReasoning":"false"}`), err: "sendReasoning"},
		{name: "null reasoning replay", opts: makeProviderOpts(`{"sendReasoning":null}`), err: "sendReasoning"},
		{name: "non-string adaptive display", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","display":false}}`), err: "thinking.display"},
		{name: "invalid thinking display", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","display":"full"}}`), err: "thinking.display"},
		{name: "empty thinking display", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","display":""}}`), err: "thinking.display"},
		{name: "null thinking display", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","display":null}}`), err: "thinking.display"},
		{name: "empty thinking type", opts: makeProviderOpts(`{"thinking":{"type":"","blockBinding":{"prefixMismatchBehavior":"error"}}}`), err: "thinking.type"},
		{name: "null block binding", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","blockBinding":null}}`), err: "thinking.blockBinding"},
		{name: "empty block binding", opts: makeProviderOpts(`{"thinking":{"blockBinding":{}}}`), err: "thinking.blockBinding.prefixMismatchBehavior"},
		{name: "invalid block binding", opts: makeProviderOpts(`{"thinking":{"type":"adaptive","blockBinding":{"prefixMismatchBehavior":"keep"}}}`), err: "thinking.blockBinding.prefixMismatchBehavior"},
	}

	for _, op := range []struct {
		name   string
		stream bool
		vertex bool
	}{
		{name: "anthropic", stream: false},
		{name: "anthropic stream", stream: true},
		{name: "vertex", vertex: true},
		{name: "vertex stream", vertex: true, stream: true},
	} {
		t.Run(op.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					var body map[string]json.RawMessage
					var betas []string
					requests := 0
					client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
						requests++
						betas = strings.FieldsFunc(strings.Join(r.Header.Values("Anthropic-Beta"), ","), func(r rune) bool { return r == ',' || r == ' ' })
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							return nil, err
						}
						return transportResponse(r, op.stream), nil
					})}
					api := requestControlsTestModel(t, client, op.vertex)
					call := provider.CallOptions{
						Prompt:          prompt,
						MaxOutputTokens: new(64),
						ProviderOptions: tc.opts,
					}
					warnings, err := requestControlsCall(t, api, call, op.stream)
					if tc.err != "" {
						require.ErrorContains(t, err, tc.err)
						assert.Zero(t, requests)
						return
					}
					require.NoError(t, err)
					require.Equal(t, 1, requests)
					assert.ElementsMatch(t, tc.betas, betas)
					if op.vertex {
						assert.NotContains(t, body, "model")
						assert.JSONEq(t, `"vertex-2023-10-16"`, string(body["anthropic_version"]))
					}
					if tc.suppressed {
						assert.JSONEq(t, reasoningSuppressed, string(body["messages"]))
						require.Len(t, warnings, 3)
						for _, warning := range warnings {
							assert.Equal(t, provider.Warning{Type: provider.WarnOther, Message: replayDisabled}, warning)
						}
					} else {
						assert.JSONEq(t, reasoningRetained, string(body["messages"]))
						if tc.compatible != "" && !op.vertex {
							require.Len(t, warnings, 1)
							assert.Equal(t, provider.WarnUnsupported, warnings[0].Type)
							assert.Equal(t, "serviceTier", warnings[0].Feature)
							assert.Contains(t, warnings[0].Details, tc.compatible)
						} else {
							assert.Empty(t, warnings)
						}
					}
					for _, key := range []string{"cache_control", "metadata", "speed", "service_tier", "inference_geo", "thinking", "send_reasoning"} {
						switch want := tc.want[key]; {
						case want != "":
							assert.JSONEq(t, want, string(body[key]), key)
						case key == "service_tier" && tc.compatible != "" && op.vertex:
							assert.Equal(t, `"`+tc.compatible+`"`, string(body[key]))
						default:
							assert.NotContains(t, body, key)
						}
					}
				})
			}
		})
	}
}

func TestThinkingConfig_UnmarshalBindingRespectsExistingMode(t *testing.T) {
	config := ThinkingConfig{
		Type:         ThinkingAdaptive,
		BlockBinding: &ThinkingBlockBinding{PrefixMismatchBehavior: ThinkingPrefixMismatchDropBlock},
	}
	require.NoError(t, json.Unmarshal([]byte(`{"display":"updates"}`), &config))
	assert.Equal(t, ThinkingConfig{
		Type:         ThinkingAdaptive,
		Display:      ThinkingDisplayUpdates,
		BlockBinding: &ThinkingBlockBinding{PrefixMismatchBehavior: ThinkingPrefixMismatchDropBlock},
	}, config)
}

func TestBuildParams_RequestControlsWithExistingSettings(t *testing.T) {
	t.Run("binding only takes precedence over inferred thinking mode", func(t *testing.T) {
		opts := provider.CallOptions{
			Prompt:          []provider.Message{provider.UserText("hello")},
			Reasoning:       provider.ReasoningHigh,
			ProviderOptions: makeProviderOpts(`{"thinking":{"blockBinding":{"prefixMismatchBehavior":"error"}}}`),
		}
		p, _, warnings, _, err := buildParams("claude-sonnet-4-6", opts, false)
		require.NoError(t, err)
		assert.Empty(t, warnings)
		assert.EqualValues(t, "high", p.OutputConfig.Effort)
		b, err := json.Marshal(p.Thinking)
		require.NoError(t, err)
		assert.JSONEq(t, `{"block_binding":{"prefix_mismatch_behavior":"error"}}`, string(b))
	})

	t.Run("prefill trims text exposed by omitted trailing reasoning", func(t *testing.T) {
		signed := provider.ReasoningPart("thinking")
		signed.ProviderOptions = makeProviderOpts(`{"signature":"sig"}`)
		unsigned := provider.ReasoningPart("unverified")
		for _, tc := range []struct {
			name  string
			part  provider.ContentPart
			send  bool
			split bool
			want  string
		}{
			{name: "suppressed", part: signed, want: "answer"},
			{name: "unsigned", part: unsigned, send: true, want: "answer"},
			{name: "retained", part: signed, send: true, want: "answer  \n"},
			{name: "suppressed in next source message", part: signed, split: true, want: "answer"},
			{name: "unsigned in next source message", part: unsigned, send: true, split: true, want: "answer"},
			{name: "retained in next source message", part: signed, send: true, split: true, want: "answer  \n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				answer := provider.TextPart("answer  \n")
				prompt := []provider.Message{provider.UserText("finish this")}
				if tc.split {
					prompt = append(prompt, provider.NewAssistantMessage(answer), provider.NewAssistantMessage(tc.part))
				} else {
					prompt = append(prompt, provider.NewAssistantMessage(answer, tc.part))
				}
				opts := provider.CallOptions{
					Prompt:          prompt,
					ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{SendReasoning: new(tc.send)}),
				}
				p, _, _, _, err := buildParams("claude-sonnet-4-6", opts, false)
				require.NoError(t, err)
				prefill := requestMessageContent(t, p.Messages[1])
				require.NotEmpty(t, prefill)
				require.NotNil(t, prefill[0].OfText)
				assert.Equal(t, tc.want, prefill[0].OfText.Text)
				if tc.send && tc.part.ProviderOptions != nil {
					require.Len(t, prefill, 2)
					require.NotNil(t, prefill[1].OfThinking)
					assert.Equal(t, "sig", prefill[1].OfThinking.Signature)
				} else {
					assert.Len(t, prefill, 1)
				}
			})
		}
	})

	t.Run("replay preserves tool order and cache ownership across sources", func(t *testing.T) {
		thinking := provider.ReasoningPart("thinking")
		thinking.ProviderOptions = makeProviderOpts(`{"signature":"opaque"}`)
		first := provider.NewAssistantMessage(provider.ToolCallPart("a", "lookup", json.RawMessage(`{}`)), provider.TextPart("first"))
		first.ProviderOptions = makeProviderOpts(`{"cacheControl":{"type":"ephemeral","ttl":"1h"}}`)
		second := provider.NewAssistantMessage(thinking, provider.ToolCallPart("b", "lookup", json.RawMessage(`{}`)), provider.TextPart("second"))
		second.ProviderOptions = makeProviderOpts(`{"cacheControl":{"type":"ephemeral","ttl":"5m"}}`)
		prompt := []provider.Message{
			provider.UserText("look up two results"), first, second,
			provider.NewToolMessage(
				provider.ToolResultPart("a", "lookup", &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "first result"}),
				provider.ToolResultPart("b", "lookup", &provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: "second result unavailable"}),
			),
		}
		for _, tc := range []struct {
			name string
			send bool
			want []string
		}{
			{name: "replayed", send: true, want: []string{"first:1h", "a", "opaque", "second:5m", "b"}},
			{name: "suppressed", want: []string{"first:1h", "second:5m", "a", "b"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p, _, _, _, err := buildParams("claude-sonnet-4-6", provider.CallOptions{
					Prompt:          prompt,
					ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{SendReasoning: new(tc.send)}),
				}, false)
				require.NoError(t, err)
				require.Len(t, p.Messages, 3)
				var got []string
				for _, block := range requestMessageContent(t, p.Messages[1]) {
					switch {
					case block.OfText != nil:
						got = append(got, block.OfText.Text+":"+string(block.OfText.CacheControl.TTL))
					case block.OfThinking != nil:
						got = append(got, block.OfThinking.Signature)
					case block.OfToolUse != nil:
						got = append(got, block.OfToolUse.ID)
					default:
						t.Errorf("unexpected assistant block: %+v", block)
					}
				}
				assert.Equal(t, tc.want, got)
				results := requestMessageContent(t, p.Messages[2])
				require.Len(t, results, 2)
				require.NotNil(t, results[0].OfToolResult)
				require.NotNil(t, results[1].OfToolResult)
				assert.Equal(t, "a", results[0].OfToolResult.ToolUseID)
				assert.Equal(t, "b", results[1].OfToolResult.ToolUseID)
				assert.True(t, results[1].OfToolResult.IsError.Value)
			})
		}
	})

	t.Run("global control and reasoning do not spend valid breakpoints", func(t *testing.T) {
		thinking := provider.ReasoningPart("thinking")
		thinking.ProviderOptions = makeProviderOpts(`{"signature":"opaque"}`)
		assistant := provider.NewAssistantMessage(thinking)
		assistant.ProviderOptions = makeProviderOpts(`{"cacheControl":{"type":"ephemeral"}}`)
		var text []provider.ContentPart
		for range maxCacheBreakpoints {
			part := provider.TextPart("cache this")
			part.ProviderOptions = makeProviderOpts(`{"cacheControl":{"type":"ephemeral"}}`)
			text = append(text, part)
		}
		for _, send := range []bool{false, true} {
			opts := provider.CallOptions{
				Prompt: []provider.Message{
					assistant,
					{Role: provider.RoleUser, Content: text},
				},
				ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{
					SendReasoning: new(send),
					CacheControl:  &CacheControlType{Type: "ephemeral"},
				}),
			}
			p, _, warnings, _, err := buildParams("claude-sonnet-4-6", opts, false)
			require.NoError(t, err)
			assert.False(t, param.IsOmitted(p.CacheControl))
			require.Len(t, warnings, 1)
			if send {
				assert.Equal(t, provider.WarnUnsupported, warnings[0].Type)
				assert.Equal(t, "cacheControl", warnings[0].Feature)
			}
			last := requestMessageContent(t, p.Messages[len(p.Messages)-1])
			require.Len(t, last, maxCacheBreakpoints)
			for _, block := range last {
				require.NotNil(t, block.OfText)
				assert.False(t, param.IsOmitted(block.OfText.CacheControl))
			}
		}
	})
}

func requestControlsTestModel(t *testing.T, client *http.Client, vertex bool) provider.LanguageModel {
	t.Helper()
	const modelID = "claude-sonnet-4-5"
	if !vertex {
		return New("dummy", modelID, WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0)))
	}
	creds := &google.Credentials{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "vertex-token"})}
	m := newVertexModel(modelID, []Option{WithRequestOptions(option.WithMaxRetries(0))})
	m.client = anthropicsdk.NewClient(vertexsdk.WithCredentials(t.Context(), "us-east5", "project", creds), option.WithHTTPClient(client))
	return m
}

func requestControlsCall(t *testing.T, model provider.LanguageModel, opts provider.CallOptions, stream bool) ([]provider.Warning, error) {
	t.Helper()
	if !stream {
		result, err := model.DoGenerate(t.Context(), opts)
		if err != nil {
			return nil, err
		}
		return result.Warnings, nil
	}
	result, err := model.DoStream(t.Context(), opts)
	if err != nil {
		return nil, err
	}
	var warnings []provider.Warning
	for part := range result.Stream {
		assert.NotEqual(t, provider.PartError, part.Type)
		if part.Type == provider.PartStreamStart {
			warnings = part.Warnings
		}
	}
	return warnings, nil
}
