package responses

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const weatherTool = `{"type":"function","name":"weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}`

func body(extra string) string {
	return `{"model":"alias","input":[{"role":"user","content":"hello"}],"store":false` + extra + `}`
}

func TestMapRequest_Accepted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  string
		check func(t *testing.T, r mappedRequest)
	}{
		{"string input", `{"model":"alias","store":false,"input":"hello"}`, func(t *testing.T, r mappedRequest) {
			require.Len(t, r.options.Prompt, 1)
			assert.Equal(t, provider.RoleUser, r.options.Prompt[0].Role)
			assert.Equal(t, "hello", r.options.Prompt[0].Content[0].Text)
		}},
		{"codex fields", body(`,"include":["reasoning.encrypted_content"],"prompt_cache_key":"k","client_metadata":{"x":"y"}`), func(t *testing.T, r mappedRequest) {
			minimal, err := mapRequest([]byte(body("")))
			require.NoError(t, err)
			target := execution.Target{Type: execution.TargetOpenAI}
			want, err := translator(minimal)(target, minimal.options)
			require.NoError(t, err)
			got, err := translator(r)(target, r.options)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}},
		{"developer and system messages", `{"model":"alias","store":false,"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"be "},{"type":"input_text","text":"brief"}]},{"role":"user","content":"hi"},{"role":"system","content":"later"}]}`, func(t *testing.T, r mappedRequest) {
			require.Len(t, r.options.Prompt, 3)
			assert.Equal(t, provider.RoleSystem, r.options.Prompt[0].Role)
			assert.Equal(t, "be brief", r.options.Prompt[0].Content[0].Text)
			assert.Equal(t, provider.RoleSystem, r.options.Prompt[2].Role)
		}},
		{"function call continuation", `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"weather?"},{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"thinking"}],"encrypted_content":"opaque"},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather","arguments":"{\"city\":\"Rio\"}","status":"completed"},{"type":"function_call_output","call_id":"call_1","output":"sunny"},{"role":"assistant","content":[{"type":"output_text","text":"Sunny.","annotations":[]}]}]}`, func(t *testing.T, r mappedRequest) {
			require.Len(t, r.options.Prompt, 4)
			assistant := r.options.Prompt[1]
			require.Len(t, assistant.Content, 1)
			assert.Equal(t, "call_1", assistant.Content[0].ToolCallID)
			assert.Equal(t, provider.RoleTool, r.options.Prompt[2].Role)
			assert.Equal(t, "weather", r.options.Prompt[2].Content[0].ToolName)
			assert.Equal(t, "sunny", r.options.Prompt[2].Content[0].Output.Text)
			assert.Equal(t, "Sunny.", r.options.Prompt[3].Content[0].Text)
		}},
		{"absent tool strict stays unset", body(`,"tools":[` + weatherTool + `],"tool_choice":"auto"`), func(t *testing.T, r mappedRequest) {
			require.Len(t, r.options.Tools, 1)
			assert.Nil(t, r.options.Tools[0].Strict)
			assert.Equal(t, provider.ToolChoiceAuto, r.options.ToolChoice.Type)
		}},
		{"codex item fields", `{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA","detail":"high"}]},{"type":"reasoning","summary":[],"content":[{"type":"reasoning_text","text":"x"}]},{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"ok","annotations":[]}]},{"type":"function_call","namespace":"","call_id":"c1","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]}],"tools":[` + weatherTool + `]}`, func(t *testing.T, r mappedRequest) {
			assert.Equal(t, []provider.Message{
				{Role: provider.RoleUser, Content: []provider.ContentPart{provider.FilePart("image/png", provider.Base64DataContent("AAAA"))}},
				{Role: provider.RoleAssistant, Content: []provider.ContentPart{provider.TextPart("ok"), provider.ToolCallPart("c1", "weather", json.RawMessage(`{}`))}},
				{Role: provider.RoleTool, Content: []provider.ContentPart{provider.ToolResultPart("c1", "weather", &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "ab"})}},
			}, r.options.Prompt)
		}},
		{"minimum token limit", body(`,"max_output_tokens":1`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, ptr(1), r.options.MaxOutputTokens)
		}},
		{"maximum token limit", body(`,"max_output_tokens":2147483647`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, ptr(2147483647), r.options.MaxOutputTokens)
		}},
		{"null token limit", body(`,"max_output_tokens":null`), func(t *testing.T, r mappedRequest) {
			assert.Nil(t, r.options.MaxOutputTokens)
		}},
		{"sampling and token limit", body(`,"max_output_tokens":256,"temperature":0.5,"top_p":0.9`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, 256, *r.options.MaxOutputTokens)
			assert.Equal(t, 0.5, *r.options.Temperature)
			assert.Equal(t, 0.9, *r.options.TopP)
		}},
		{"images", `{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_image","image_url":"https://example.com/a.png","detail":"auto"},{"type":"input_image","image_url":"http://example.com/a.png","detail":"low"},{"type":"input_image","image_url":"https://example.com/a.png","detail":"original"}]}]}`, func(t *testing.T, r mappedRequest) {
			assert.Equal(t, []provider.ContentPart{
				provider.FilePart("image/png", provider.Base64DataContent("AAAA")),
				provider.FilePart("image/*", provider.URLDataContent("https://example.com/a.png")),
				provider.FilePart("image/*", provider.URLDataContent("http://example.com/a.png")),
				provider.FilePart("image/*", provider.URLDataContent("https://example.com/a.png")),
			}, r.options.Prompt[0].Content)
		}},
		{"reasoning and text settings", body(`,"reasoning":{"effort":"high","summary":"auto"},"text":{"verbosity":"low","format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object"}}}`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, provider.ReasoningHigh, r.options.Reasoning)
			assert.Equal(t, "auto", r.reasoningSummary)
			assert.Equal(t, "low", r.verbosity)
			assert.True(t, r.strictOutput)
			require.NotNil(t, r.options.ResponseFormat)
			assert.Equal(t, "answer", *r.options.ResponseFormat.Name)
		}},
		{"text format and no tools", body(`,"tools":[` + weatherTool + `],"tool_choice":"none","text":{"format":{"type":"text"}}`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, provider.ToolChoiceNone, r.options.ToolChoice.Type)
			assert.Nil(t, r.options.ResponseFormat)
		}},
		{"JSON object and required tool", body(`,"tools":[` + weatherTool + `],"tool_choice":"required","text":{"format":{"type":"json_object"}}`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, provider.ToolChoiceRequired, r.options.ToolChoice.Type)
			assert.True(t, r.jsonOutput)
			assert.Equal(t, &provider.ResponseFormat{Type: provider.ResponseFormatJSON}, r.options.ResponseFormat)
		}},
		{"named tool choice", body(`,"tools":[` + weatherTool + `],"tool_choice":{"type":"function","name":"weather"}`), func(t *testing.T, r mappedRequest) {
			assert.Equal(t, provider.ToolChoiceTool, r.options.ToolChoice.Type)
			assert.Equal(t, "weather", r.options.ToolChoice.ToolName)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := mapRequest([]byte(tc.body))
			require.NoError(t, err)
			tc.check(t, r)
		})
	}
}

func TestMapRequest_Refused(t *testing.T) {
	for _, raw := range []string{
		`null`,
		body(`,"previous_response_id":"resp_1"`),
		`{"model":"alias","store":false,"input":[{"type":"item_reference","id":"item_1"}]}`,
		body(`,"store":true`),
		body(`,"max_output_tokens":0`),
		body(`,"max_output_tokens":2147483648`),
		body(`,"max_output_tokens":1.5`),
		body(`,"temperature":3`),
		body(`,"top_p":-0.1`),
		`{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://a/b.png","detail":"sharp"}]}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}],"tools":[` + weatherTool + `]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":null}],"tools":[` + weatherTool + `]}`,
		`{"model":"alias","input":"hello"}`,
		body(`,"instructions":"x"`),
		body(`,"include":["file_search_call.results"]`),
		body(`,"client_metadata":"x"`),
		body(`,"tools":[{"type":"web_search","name":"x"}]`),
		body(`,"tools":[{"type":"web_search"}],"tool_choice":{"type":"web_search"}`),
		body(`,"tools":[{"type":"function","name":"weather","external_web_access":false}]`),
		body(`,"tools":[{"type":"namespace","name":"ns","tools":[{"type":"custom","name":"apply_patch"}]}]`),
		body(`,"tools":[{"type":"namespace","name":"ns","tools":[]}]`),
		body(`,"tools":[{"type":"namespace","name":"ns","tools":[` + weatherTool + `,` + weatherTool + `]}]`),
		body(`,"tools":[{"type":"namespace","name":"ns","tools":[` + weatherTool + `]}],"tool_choice":{"type":"function","name":"ns__weather"}`),
		`{"model":"alias","store":false,"input":[{"type":"function_call","namespace":"missing","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":"x"}]}`,
		body(`,"tools":[{"type":"custom","name":"apply_patch","format":{"type":"text"}}]`),
		body(`,"tools":[` + weatherTool + `,` + weatherTool + `]`),
		body(`,"tool_choice":"required"`),
		body(`,"tool_choice":{"type":"function","name":"missing"}`),
		body(`,"reasoning":{"effort":"max"}`),
		body(`,"reasoning":{"summary":"long"}`),
		body(`,"text":{"verbosity":"loud"}`),
		body(`,"text":{"format":{"type":"json_schema","name":"x","schema":{"$ref":"https://private/"}}}`),
		`{"model":"","input":"x"}`,
		`{"model":"alias","store":false,"input":[]}`,
		`{"model":"alias","store":false,"input":[{"type":"custom_tool_call","call_id":"c","name":"apply_patch","input":"x"}]}`,
		`{"model":"alias","store":false,"input":[{"type":"custom_tool_call_output","call_id":"c","output":"x"}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call_output","call_id":"orphan","output":"x"}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call_output","call_id":"c","output":"x"},{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"}]}`,
		`{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"input_file","file_id":"f"}]}]}`,
		`{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"output_text","text":"x"}]}]}`,
		`{"model":"alias","store":false,"input":[{"role":"user","content":[{"type":"input_image","image_url":"file:///etc/passwd"}]}]}`,
		`{"model":"alias","store":false,"input":[{"role":"developer","content":[{"type":"input_image","image_url":"https://a/b.png"}]}]}`,
		`{"model":"alias","store":false,"input":[{"role":"tool","content":"x"}]}`,
		`{"model":"alias","input":null}`,
		`{"model":"alias","store":false,"input":[{"role":"user","content":null}]}`,
		`{"model":"alias","store":false,"input":[{"role":"developer","content":null}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":"x"}]}`,
		`{"model":"alias","store":false,"input":[{"type":"function_call","call_id":"c","name":"weather","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":"x"},{"type":"function_call_output","call_id":"c","output":"x"}]}`,
		body(`,"text":{"format":{"type":"json_object","schema":{"type":"object"}}}`),
	} {
		t.Run(raw, func(t *testing.T) {
			_, err := mapRequest([]byte(raw))
			require.ErrorIs(t, err, errRequest)
		})
	}
}

func TestTranslator_Targets(t *testing.T) {
	r, err := mapRequest([]byte(body(`,"parallel_tool_calls":false,"reasoning":{"summary":"auto"},"text":{"verbosity":"low"}`)))
	require.NoError(t, err)
	for _, tc := range []struct {
		target execution.Target
		want   string
	}{
		{execution.Target{Type: execution.TargetOpenAI}, `{"openai":{"store":false,"strictJsonSchema":false,"parallelToolCalls":false,"reasoningSummary":"auto","textVerbosity":"low"}}`},
		{execution.Target{Type: execution.TargetOpenAICompatible, ProviderName: "vendor.chat"}, `{"vendor":{"store":false,"strictJsonSchema":false,"parallel_tool_calls":false}}`},
		{execution.Target{Type: execution.TargetAnthropic}, `{"anthropic":{"disableParallelToolUse":true}}`},
		{execution.Target{Type: execution.TargetBedrock}, `{"anthropic":{"disableParallelToolUse":true}}`},
	} {
		t.Run(string(tc.target.Type), func(t *testing.T) {
			options, err := translator(r)(tc.target, r.options)
			require.NoError(t, err)
			encoded, err := json.Marshal(options.ProviderOptions)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(encoded))
			assert.Nil(t, r.options.ProviderOptions)
		})
	}
	_, err = translator(r)(execution.Target{Type: "unknown"}, r.options)
	require.ErrorIs(t, err, execution.ErrTranslation)
}

func TestMapRequest_WebSearchAndNamespaces(t *testing.T) {
	search := `{"type":"web_search","external_web_access":false,"search_content_types":["text","image"]}`
	spawn := `{"type":"function","name":"spawn_agent","description":"d","strict":false,"parameters":{"type":"object","properties":{"task":{"type":"string"}}}}`
	agents := `{"type":"namespace","name":"multi_agent_v1","description":"Tools for sub-agents.","tools":[` + spawn + `]}`

	t.Run("web search is not forwarded and is noted", func(t *testing.T) {
		r, err := mapRequest([]byte(body(`,"tools":[` + search + `,` + weatherTool + `]`)))
		require.NoError(t, err)
		require.Len(t, r.options.Tools, 1)
		assert.Equal(t, "weather", r.options.Tools[0].Name)
		assert.Equal(t, []string{"web_search"}, r.unsupported)
	})

	t.Run("only web search declares no provider tools", func(t *testing.T) {
		r, err := mapRequest([]byte(body(`,"tools":[` + search + `]`)))
		require.NoError(t, err)
		assert.Empty(t, r.options.Tools)
		assert.Nil(t, r.options.ToolChoice)
		_, err = mapRequest([]byte(body(`,"tools":[` + search + `],"tool_choice":"required"`)))
		require.ErrorIs(t, err, errRequest)
	})

	t.Run("web search history is dropped", func(t *testing.T) {
		r, err := mapRequest([]byte(`{"model":"alias","store":false,"input":[{"role":"user","content":"hi"},{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"x"}},{"role":"user","content":"again"}]}`))
		require.NoError(t, err)
		require.Len(t, r.options.Prompt, 2)
	})

	t.Run("namespaced function is flattened and mapped back", func(t *testing.T) {
		r, err := mapRequest([]byte(`{"model":"alias","store":false,"tools":[` + agents + `,` + weatherTool + `],"input":[{"role":"user","content":"go"},{"type":"function_call","namespace":"multi_agent_v1","call_id":"c1","name":"spawn_agent","arguments":"{\"task\":\"x\"}"},{"type":"function_call_output","call_id":"c1","output":"done"}]}`))
		require.NoError(t, err)
		require.Len(t, r.options.Tools, 2)
		assert.Equal(t, "multi_agent_v1__spawn_agent", r.options.Tools[0].Name)
		assert.Equal(t, "weather", r.options.Tools[1].Name)
		assert.Equal(t, "multi_agent_v1__spawn_agent", r.options.Prompt[1].Content[0].ToolName)
		name, namespace := r.clientTool("multi_agent_v1__spawn_agent")
		assert.Equal(t, "spawn_agent", name)
		assert.Equal(t, "multi_agent_v1", *namespace)
		name, namespace = r.clientTool("weather")
		assert.Equal(t, "weather", name)
		assert.Nil(t, namespace)
	})

	t.Run("long and colliding names stay valid and unique", func(t *testing.T) {
		long := strings.Repeat("n", 40)
		fn := func(name string) string {
			return `{"type":"function","name":"` + name + `"}`
		}
		tools := []string{
			`{"type":"namespace","name":"` + long + `","tools":[` + fn(strings.Repeat("a", 40)) + `]}`,
			`{"type":"namespace","name":"a","tools":[` + fn("b__c") + `]}`,
			`{"type":"namespace","name":"a__b","tools":[` + fn("c") + `]}`,
			fn("a__b__c"),
		}
		r, err := mapRequest([]byte(body(`,"tools":[` + strings.Join(tools, ",") + `]`)))
		require.NoError(t, err)
		seen := map[string]bool{}
		for _, tl := range r.options.Tools {
			assert.True(t, namePattern.MatchString(tl.Name), tl.Name)
			assert.False(t, seen[tl.Name], tl.Name)
			seen[tl.Name] = true
		}
		require.Len(t, seen, 4)
		assert.True(t, seen["a__b__c"], "the top-level function keeps its name")
		again, err := mapRequest([]byte(body(`,"tools":[` + strings.Join(tools, ",") + `]`)))
		require.NoError(t, err)
		assert.Equal(t, r.options.Tools, again.options.Tools, "the same request flattens the same way")
	})

	t.Run("same pair keeps its name when other tools change", func(t *testing.T) {
		a, err := mapRequest([]byte(body(`,"tools":[` + agents + `]`)))
		require.NoError(t, err)
		b, err := mapRequest([]byte(body(`,"tools":[` + weatherTool + `,` + agents + `]`)))
		require.NoError(t, err)
		assert.Equal(t, a.options.Tools[0].Name, b.options.Tools[1].Name)
	})

	t.Run("responses lite shape has its own refusal", func(t *testing.T) {
		_, err := mapRequest([]byte(`{"model":"alias","store":false,"input":[{"type":"additional_tools","tools":[]},{"role":"user","content":"hi"}]}`))
		require.ErrorIs(t, err, errClientMode)
	})
}
