package openai

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdditionalTools_RegisteredDefinition(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", streaming), func(t *testing.T) {
			const storedList = `[{"type":"function","name":"lookup","description":"from history","parameters":{"type":"string"},"strict":true,"defer_loading":true},{"type":"function","name":"removed","parameters":{}},{"type":"function","name":"lookup","parameters":{},"defer_loading":false}]`
			const canonicalList = `[{"type":"function","name":"lookup","description":"registered","parameters":{"type":"object"},"strict":false}]`
			opts := provider.CallOptions{
				Prompt: additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+storedList+`}}`)),
				Tools:  []provider.Tool{{Type: provider.ToolTypeFunction, Name: "lookup", Description: "registered", InputSchema: json.RawMessage(`{"type":"object"}`)}},
			}
			second := opts.Prompt[0].Content[0]
			second.ToolCallID = "lookup_2"
			opts.Prompt[0].Content = append(opts.Prompt[0].Content, second)
			body := captureAdditionalToolsRequest(t, opts, streaming)
			item := additionalToolItem(canonicalList)
			assert.JSONEq(t, `[`+additionalResult+`,`+item+`,{"type":"function_call_output","call_id":"lookup_2","output":"found"},`+item+`]`, string(body.Input))
			assert.Equal(t, []provider.Warning{
				{Type: provider.WarnUnsupported, Feature: `additionalTools entry "lookup"`, Details: "the history entry sets strict and defer_loading differently from the registered tool; the registered definition is sent"},
				{Type: provider.WarnUnsupported, Feature: "additionalTools", Details: `additional tool definitions are only sent for tools registered in the request; dropped the definitions of unregistered tools: "removed"`},
			}, body.Warnings)
		})
	}
}

func TestAdditionalTools_RegistryChangesDuringContinuation(t *testing.T) {
	const historyLookup = `{"type":"function","name":"lookup","parameters":{"type":"string"},"strict":true}`
	const removedFirst = `{"type":"function","name":"gone","parameters":{}}`
	const removedSecond = `{"type":"function","name":"gone_second","parameters":{}}`
	const canonical = `[{"type":"function","name":"lookup","parameters":{"type":"object"},"strict":false}]`
	const wrapper = `{"type":"function_call_output","call_id":"call_parallel","output":"weather\ncityAttractions"}`
	const dropWarning = "additional tool definitions are only sent for tools registered in the request; dropped the definitions of unregistered tools: "
	lookup := provider.Tool{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(`{"type":"object"}`)}
	mismatch := provider.Warning{Type: provider.WarnUnsupported, Feature: `additionalTools entry "lookup"`, Details: "the history entry sets strict differently from the registered tool; the registered definition is sent"}

	for _, tc := range []struct {
		name      string
		grouped   bool
		firstList string
		wantInput string
		warnings  []provider.Warning
	}{
		{
			name: "ordinary changed and removed", firstList: `[` + historyLookup + `,` + removedFirst + `]`,
			wantInput: additionalResult + "," + additionalToolItem(canonical),
			warnings:  []provider.Warning{mismatch, {Type: provider.WarnUnsupported, Feature: "additionalTools", Details: dropWarning + `"gone"`}},
		},
		{
			name: "ordinary all removed", firstList: `[` + removedFirst + `]`, wantInput: additionalResult,
			warnings: []provider.Warning{{Type: provider.WarnUnsupported, Feature: "additionalTools", Details: dropWarning + `"gone"`}},
		},
		{
			name: "grouped changed and removed", grouped: true, firstList: `[` + historyLookup + `,` + removedFirst + `]`,
			wantInput: wrapper + "," + additionalToolItem(canonical),
			warnings:  []provider.Warning{mismatch, {Type: provider.WarnUnsupported, Feature: "additionalTools", Details: dropWarning + `"gone", "gone_second"`}},
		},
		{
			name: "grouped all removed", grouped: true, firstList: `[` + removedFirst + `]`, wantInput: wrapper,
			warnings: []provider.Warning{{Type: provider.WarnUnsupported, Feature: "additionalTools", Details: dropWarning + `"gone", "gone_second"`}},
		},
	} {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, streaming), func(t *testing.T) {
				opts := provider.CallOptions{Tools: []provider.Tool{lookup}}
				if tc.grouped {
					opts.Prompt = parallelHistory(t)
					opts.ProviderOptions = withOpenAIOptions(OpenAIResponsesOptions{Conversation: "conv_1"})
					setAdditionalToolsOnParallelResult(t, &opts.Prompt[1].Content[1], tc.firstList)
					setAdditionalToolsOnParallelResult(t, &opts.Prompt[1].Content[0], "["+removedSecond+"]")
				} else {
					opts.Prompt = additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+tc.firstList+`}}`))
				}
				body := captureAdditionalToolsRequest(t, opts, streaming)
				assert.JSONEq(t, "["+tc.wantInput+"]", string(body.Input))
				assert.Equal(t, tc.warnings, body.Warnings)
			})
		}
	}
}

func TestAdditionalTools_RegisteredNamespacesAndRestrictions(t *testing.T) {
	const fn = `{"type":"function","name":"lookup","parameters":{}}`
	const blocked = `{"type":"function","name":"blocked","parameters":{}}`
	const namespacedEntry = `{"type":"namespace","name":"catalog","description":"from history","tools":[{"type":"function","name":"child","parameters":{"type":"string"}},{"type":"function","name":"removed_child","parameters":{}}]}`
	const custom = `{"type":"custom","name":"query","description":"from history","format":{"type":"text"}}`
	const namespaceResult = `{"type":"namespace","name":"catalog","description":"registered catalog","tools":[` + additionalChild + `]}`
	const canonicalLookup = `{"type":"function","name":"lookup","parameters":{},"strict":false}`
	tools := []provider.Tool{
		{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(`{}`)},
		{Type: provider.ToolTypeFunction, Name: "blocked", InputSchema: json.RawMessage(`{}`), ProviderOptions: provider.BuildProviderOptions(OpenAIToolOptions{AllowedCallers: []OpenAIAllowedCaller{OpenAIAllowedCallerProgrammatic}})},
		{Type: provider.ToolTypeFunction, Name: "not_requested", InputSchema: json.RawMessage(`{}`), ProviderOptions: provider.BuildProviderOptions(OpenAIToolOptions{Namespace: &OpenAIToolNamespaceOptions{Name: "catalog", Description: "registered catalog"}})},
		{Type: provider.ToolTypeFunction, Name: "child", InputSchema: json.RawMessage(`{}`), ProviderOptions: provider.BuildProviderOptions(OpenAIToolOptions{Namespace: &OpenAIToolNamespaceOptions{Name: "catalog", Description: "registered catalog"}})},
		{Type: provider.ToolTypeProvider, ID: toolIDCustom, Name: "query", Args: map[string]json.RawMessage{"format": json.RawMessage(`{"type":"grammar","syntax":"lark","definition":"start: WORD"}`)}},
	}
	for _, tc := range []struct {
		name         string
		list         string
		allowed      *AllowedToolsOption
		wantList     string
		wantWarnings []provider.Warning
	}{
		{
			name: "canonical namespace, custom and caller restriction", list: `[` + namespacedEntry + `,` + blocked + `,` + custom + `]`,
			wantList: `[` + namespaceResult + `,` + additionalCustom + `]`,
			wantWarnings: []provider.Warning{
				{Type: provider.WarnUnsupported, Feature: `additionalTools entry "blocked"`, Details: "the registered tool restricts allowed callers, which a definition loaded from history cannot express; the entry is not loaded"},
				{Type: provider.WarnUnsupported, Feature: "additionalTools", Details: `additional tool definitions are only sent for tools registered in the request; dropped the definitions of unregistered tools: "removed_child"`},
			},
		},
		{
			name: "allowed tools cannot be bypassed", list: `[` + fn + `,` + namespacedEntry + `,` + blocked + `,` + custom + `]`,
			allowed: &AllowedToolsOption{ToolNames: []string{"lookup"}}, wantList: `[` + canonicalLookup + `]`,
			wantWarnings: []provider.Warning{
				{Type: provider.WarnUnsupported, Feature: `additionalTools namespace "catalog"`, Details: "tool namespaces cannot be loaded while allowedTools restricts the callable tools; the entry is not loaded"},
				{Type: provider.WarnUnsupported, Feature: `additionalTools entry "blocked"`, Details: "the tool is not part of allowedTools for this request; the entry is not loaded"},
				{Type: provider.WarnUnsupported, Feature: `additionalTools entry "query"`, Details: "the tool is not part of allowedTools for this request; the entry is not loaded"},
			},
		},
		{
			name: "no eligible namespace members", list: `[{"type":"namespace","name":"catalog","description":"","tools":[` + fn + `]}]`,
			wantWarnings: []provider.Warning{{Type: provider.WarnUnsupported, Feature: "additionalTools", Details: `additional tool definitions are only sent for tools registered in the request; dropped the definitions of unregistered tools: "lookup"`}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, streaming := range []bool{false, true} {
				opts := provider.CallOptions{
					Prompt:          additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+tc.list+`}}`)),
					Tools:           tools,
					ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{AllowedTools: tc.allowed}),
				}
				body := captureAdditionalToolsRequest(t, opts, streaming)
				want := additionalResult
				if tc.wantList != "" {
					want += "," + additionalToolItem(tc.wantList)
				}
				assert.JSONEq(t, "["+want+"]", string(body.Input))
				assert.Equal(t, tc.wantWarnings, body.Warnings)
			}
		})
	}
}

func TestAdditionalTools_PinnedAliasAndDeferredAllowlist(t *testing.T) {
	const selectors = `[{"type":"function","name":"web_search","parameters":{}},{"type":"function","name":"deferred","parameters":{}},{"type":"function","name":"safe","parameters":{}}]`
	const definitions = `[{"type":"function","name":"web_search","parameters":{},"strict":false},{"type":"function","name":"deferred","parameters":{},"strict":false,"defer_loading":true},{"type":"function","name":"safe","parameters":{},"strict":false}]`
	opts := provider.CallOptions{
		Prompt: additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+selectors+`}}`)),
		Tools: []provider.Tool{
			{Type: provider.ToolTypeProvider, ID: toolIDWebSearch, Name: "browse"},
			{Type: provider.ToolTypeFunction, Name: "web_search", InputSchema: json.RawMessage(`{}`)},
			{Type: provider.ToolTypeFunction, Name: "deferred", InputSchema: json.RawMessage(`{}`), ProviderOptions: provider.BuildProviderOptions(OpenAIToolOptions{DeferLoading: new(true)})},
			{Type: provider.ToolTypeFunction, Name: "safe", InputSchema: json.RawMessage(`{}`)},
		},
		ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{AllowedTools: &AllowedToolsOption{ToolNames: []string{"browse", "deferred", "safe"}}}),
	}
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", streaming), func(t *testing.T) {
			body := captureAdditionalToolsRequest(t, opts, streaming)
			assert.JSONEq(t, "["+additionalResult+","+additionalToolItem(definitions)+"]", string(body.Input))
			assert.JSONEq(t, `{"type":"allowed_tools","mode":"auto","tools":[{"type":"web_search"},{"type":"function","name":"safe"}]}`, string(body.ToolChoice))
			assert.Equal(t, []provider.Warning{{
				Type: provider.WarnUnsupported, Feature: `allowedTools entry "deferred"`,
				Details: "deferred tools are not visible to tool_choice.allowed_tools; the tool is removed from the allowed tools",
			}}, body.Warnings)
		})
	}
}

func TestAdditionalTools_PaddedRegisteredCustomArgs(t *testing.T) {
	const history = `[{"type":"custom","name":"query","format":{"type":"text"}}]`
	const canonical = `[{"type":"custom","name":"query","description":"registered","format":{"type":"grammar","syntax":"regex","definition":".+"}}]`
	opts := provider.CallOptions{
		Prompt: additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+history+`}}`)),
		Tools: []provider.Tool{{Type: provider.ToolTypeProvider, ID: toolIDCustom, Name: "query", Args: map[string]json.RawMessage{
			"description": json.RawMessage(` "registered" `),
			"async":       json.RawMessage(` false `),
			"format":      json.RawMessage(` {"type":"grammar","syntax":"regex","definition":".+"} `),
		}}},
	}
	for _, streaming := range []bool{false, true} {
		body := captureAdditionalToolsRequest(t, opts, streaming)
		assert.JSONEq(t, "["+additionalResult+","+additionalToolItem(canonical)+"]", string(body.Input))
	}
}

func TestAdditionalTools_DroppedWarningUTF16(t *testing.T) {
	for _, tc := range []struct {
		id   string
		name string
		want string
	}{
		{id: "at bound", name: strings.Repeat("😀", 40), want: `"` + strings.Repeat("😀", 40) + `"`},
		{id: "past bound", name: strings.Repeat("😀", 41), want: `"` + strings.Repeat("😀", 40) + `..."`},
		{id: "split pair", name: "a" + strings.Repeat("😀", 40), want: `"a` + strings.Repeat("😀", 39) + `\ud83d..."`},
	} {
		t.Run(tc.id, func(t *testing.T) {
			partOpts := provider.BuildProviderOptions(OpenAIPartOptions{AdditionalTools: []OpenAIAdditionalTool{{
				Type: OpenAIAdditionalToolFunction, Name: tc.name, Parameters: json.RawMessage(`{}`),
			}}})
			body := captureAdditionalToolsRequest(t, provider.CallOptions{Prompt: additionalResultPrompt(partOpts)}, false)
			require.Len(t, body.Warnings, 1)
			assert.True(t, strings.HasSuffix(body.Warnings[0].Details, ": "+tc.want), body.Warnings[0].Details)
		})
	}
}

func TestAdditionalTools_DroppedWarningBound(t *testing.T) {
	longName := strings.Repeat("a", 100)
	var declarations []OpenAIAdditionalTool
	for _, name := range []string{longName, "b", "c", "b", "d", "e", "f", "g"} {
		declarations = append(declarations, OpenAIAdditionalTool{Type: OpenAIAdditionalToolFunction, Name: name, Parameters: json.RawMessage(`{}`)})
	}
	opts := provider.CallOptions{Prompt: additionalResultPrompt(provider.BuildProviderOptions(OpenAIPartOptions{AdditionalTools: declarations}))}
	body := captureAdditionalToolsRequest(t, opts, true)
	assert.JSONEq(t, "["+additionalResult+"]", string(body.Input))
	require.Len(t, body.Warnings, 1)
	assert.Equal(t, "additionalTools", body.Warnings[0].Feature)
	assert.Contains(t, body.Warnings[0].Details, `"`+strings.Repeat("a", 80)+`...", "b", "c", "d", "e" and 2 more`)
	assert.NotContains(t, body.Warnings[0].Details, longName)
}

func TestAdditionalTools_RegisteredOptionsUseActiveNamespace(t *testing.T) {
	const definition = `[{"type":"function","name":"lookup","parameters":{}}]`
	tool := provider.Tool{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(`{}`),
		ProviderOptions: additionalOptions(t, `{"azure":{"allowedCallers":[]},"openai":{"deferLoading":true}}`)}
	loaded := additionalResult + "," + additionalToolItem(`[{"type":"function","name":"lookup","parameters":{},"strict":false,"defer_loading":true}]`)
	for _, tc := range []struct {
		azureCall bool
		identity  string
		want      string
	}{
		{identity: "openai", want: loaded},
		{identity: "openai", azureCall: true, want: loaded},
		{identity: "custom.azure", want: additionalResult},
	} {
		name := tc.identity
		if tc.azureCall {
			name += "/azure-call-options"
		}
		t.Run(name, func(t *testing.T) {
			opts := provider.CallOptions{Prompt: additionalResultPrompt(additionalOptions(t, `{"openai":{"additionalTools":`+definition+`}}`)), Tools: []provider.Tool{tool}}
			if tc.azureCall {
				opts.ProviderOptions = withAzureOptions(t, OpenAIResponsesOptions{Instructions: "azure-only"})
			}
			body := captureAdditionalToolsRequest(t, opts, false, WithProviderName(tc.identity))
			assert.JSONEq(t, "["+tc.want+"]", string(body.Input))
			if tc.identity == "custom.azure" {
				require.Len(t, body.Warnings, 1)
				assert.Contains(t, body.Warnings[0].Details, "restricts allowed callers")
			} else {
				assert.Empty(t, body.Warnings)
			}
		})
	}
}
