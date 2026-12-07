package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func executeSearch(t *testing.T, tool Tool, query string) []ToolSearchCandidate {
	t.Helper()
	input, err := json.Marshal(toolSearchInput{Query: query})
	require.NoError(t, err)
	output, err := tool.Execute(t.Context(), input, ToolExecutionOptions{})
	require.NoError(t, err)
	require.NoError(t, ToolSearch().OutputSchema.Validate(output))
	var result toolSearchOutput
	require.NoError(t, json.Unmarshal(output, &result))
	require.NotNil(t, result.Tools)
	return result.Tools
}

func discoveryTool(t *testing.T) Tool {
	t.Helper()
	return Tool{DeferLoading: true, Description: "Weather forecast", InputSchema: testMustSchema(t, `{"type":"object","properties":{},"additionalProperties":false}`), Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		return json.RawMessage(`"sunny"`), nil
	}}
}

func discoveryCaller() Tool {
	return Tool{Caller: &ToolCaller{Type: ToolCallerLocal, Bind: func(ToolSet) Tool { return Tool{} }, PrepareModelMessage: func(ToolSet) *string { message := "catalog"; return &message }}}
}

func TestToolSearch_Contract(t *testing.T) {
	tool := ToolSearch()
	assert.Equal(t, UserToolFunction, tool.Type)
	assert.Equal(t, "Search for tools by keywords in their names and descriptions. Returns up to five matching tools. "+
		"Matches become available on the next model step, after this execution finishes. "+
		"Wait for their tool definitions before calling the discovered tools. If no tools match, try different keywords.", tool.Description)
	t.Run("nil option is equivalent to default", func(t *testing.T) {
		withNil := ToolSearch(nil)
		assert.Equal(t, tool.Description, withNil.Description)
		assert.Equal(t, tool.InputSchema.JSON(), withNil.InputSchema.JSON())
		assert.Equal(t, tool.OutputSchema.JSON(), withNil.OutputSchema.JSON())

		for _, search := range []Tool{tool, withNil} {
			registry := ToolSet{"search": search}
			for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
				registry[name] = Tool{DeferLoading: true, Description: "weather"}
			}
			state, err := newToolSearchState(registry, nil)
			require.NoError(t, err)
			matches := executeSearch(t, state.prepare(registry, nil, false, nil)["search"], "weather")
			require.Len(t, matches, 5)
			assert.Equal(t, []string{"a", "b", "c", "d", "e", "search"}, slices.Sorted(maps.Keys(state.prepare(registry, nil, false, nil))))
		}
	})
	t.Run("upstream schema shapes", func(t *testing.T) {
		assert.JSONEq(t, `{
			"type": "object",
			"properties": {"query": {"type": "string", "minLength": 1}},
			"required": ["query"],
			"additionalProperties": false
		}`, string(tool.InputSchema.JSON()))
		assert.JSONEq(t, `{
			"type": "object",
			"properties": {
				"tools": {
					"type": "array",
					"items": {
						"type": "object",
						"properties": {"name": {"type": "string"}, "description": {"type": "string"}},
						"required": ["name"],
						"additionalProperties": false
					}
				}
			},
			"required": ["tools"],
			"additionalProperties": false
		}`, string(tool.OutputSchema.JSON()))
	})
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"query", `{"query":"weather"}`, true}, {"whitespace", `{"query":" "}`, true}, {"empty", `{"query":""}`, false}, {"extra", `{"query":"weather","limit":1}`, false}, {"missing", `{}`, false}, {"wrong type", `{"query":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tool.InputSchema.Validate(json.RawMessage(tc.input))
			if tc.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
	t.Run("unbound", func(t *testing.T) {
		_, err := tool.Execute(t.Context(), json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
		require.ErrorContains(t, err, "must be bound")
	})
	t.Run("copy and arbitrary name", func(t *testing.T) {
		copied := tool
		copied.Description = "Custom search"
		copied.NeedsApproval = ApprovalRequired()
		registry := ToolSet{"find": copied, "getWeather": discoveryTool(t)}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		first := state.prepare(registry, nil, false, nil)
		matches := executeSearch(t, first["find"], "weather")
		require.Len(t, matches, 1)
		assert.Equal(t, "getWeather", matches[0].Name)
		assert.Equal(t, "Custom search", first["find"].Description)
		assert.Equal(t, copied.NeedsApproval, first["find"].NeedsApproval)
		assert.NotContains(t, first, "getWeather")
		assert.Contains(t, state.prepare(registry, nil, false, nil), "getWeather")
		_, err = registry["find"].Execute(t.Context(), json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
		assert.ErrorContains(t, err, "must be bound")
	})
	t.Run("ordinary tool is not search", func(t *testing.T) {
		state, err := newToolSearchState(ToolSet{"search": {Description: tool.Description}}, nil)
		require.NoError(t, err)
		assert.Nil(t, state)
	})
}

func TestToolSearch_Descriptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool Tool
		want *string
	}{
		{name: "absent"}, {name: "static", tool: Tool{Description: "static"}, want: new("static")},
		{name: "callback", tool: Tool{Description: "ignored", DescriptionFunc: func(opts ToolDescriptionOptions) string { return opts.Context.(string) }}, want: new("current")},
		{name: "empty callback", tool: Tool{Description: "ignored", DescriptionFunc: func(ToolDescriptionOptions) string { return "" }}, want: new("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveToolDescription(tc.tool, "current"))
			original := ToolSet{"tool": tc.tool}
			resolved := resolveToolDescriptions(original, "current")
			if tc.want != nil {
				assert.Equal(t, *tc.want, resolved["tool"].Description)
			}
			assert.Nil(t, resolved["tool"].DescriptionFunc)
			if tc.tool.DescriptionFunc != nil {
				assert.NotNil(t, original["tool"].DescriptionFunc)
			}
			assert.Equal(t, tc.tool.Description, original["tool"].Description)
			defs, _ := toolSetToProviderTools(resolved)
			require.Len(t, defs, 1)
			assert.Equal(t, resolved["tool"].Description, defs[0].Description)
		})
	}
	t.Run("execution context and presence", func(t *testing.T) {
		registry := ToolSet{"search": ToolSearch(), "capability": {DeferLoading: true, DescriptionFunc: func(opts ToolDescriptionOptions) string { return opts.Context.(string) }}, "emptyWeather": {DeferLoading: true, DescriptionFunc: func(ToolDescriptionOptions) string { return "" }}, "noWeather": {DeferLoading: true}}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		first := state.prepare(registry, nil, false, "Meteorology")
		matches := executeSearch(t, first["search"], "meteorology")
		require.Len(t, matches, 1)
		assert.Equal(t, new("Meteorology"), matches[0].Description)
		matches = executeSearch(t, first["search"], "weather")
		require.Len(t, matches, 2)
		assert.Equal(t, new(""), matches[0].Description)
		assert.Nil(t, matches[1].Description)
		second := resolveToolDescriptions(state.prepare(registry, nil, false, "Atmosphere"), "Atmosphere")
		assert.Equal(t, "Atmosphere", second["capability"].Description)
		assert.NotNil(t, registry["capability"].DescriptionFunc)
	})
	t.Run("typed tool can defer", func(t *testing.T) {
		tool, err := TypedTool(TypedToolDef[struct{}, string]{Execute: func(context.Context, struct{}, ToolExecutionOptions) (string, error) { return "ok", nil }})
		require.NoError(t, err)
		tool.DeferLoading = true
		tool.DescriptionFunc = func(ToolDescriptionOptions) string { return "typed capability" }
		state, err := newToolSearchState(ToolSet{"typed": tool, "search": ToolSearch()}, nil)
		require.NoError(t, err)
		matches := executeSearch(t, state.prepare(ToolSet{"typed": tool, "search": ToolSearch()}, nil, false, nil)["search"], "capability")
		require.Len(t, matches, 1)
		assert.Equal(t, "typed", matches[0].Name)
	})
}

func TestToolSearch_RouteValidation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		caller      Tool
		deferSearch bool
		routes      ToolRoutes
		want        string
	}{
		{name: "direct"}, {name: "empty", routes: ToolRoutes{"weather": {}}}, {name: "local", caller: discoveryCaller(), routes: ToolRoutes{"weather": {Callers: []string{"code"}}}},
		{name: "provider", caller: Tool{Caller: &ToolCaller{Type: ToolCallerProvider, PrepareProviderOptions: func(opts provider.ProviderOptions) provider.ProviderOptions { return opts }}}, routes: ToolRoutes{"weather": {Callers: []string{"code"}}}, want: "local caller"},
		{name: "description-only local", caller: Tool{Caller: &ToolCaller{Type: ToolCallerLocal, Bind: func(ToolSet) Tool { return Tool{} }}}, routes: ToolRoutes{"weather": {Callers: []string{"code"}}}, want: "PrepareModelMessage"},
		{name: "unknown caller", routes: ToolRoutes{"weather": {Callers: []string{"unknown"}}}, want: "invalid caller"},
		{name: "deferred search", deferSearch: true, want: "must not defer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			search := ToolSearch()
			search.DeferLoading = tc.deferSearch
			registry := ToolSet{"search": search, "weather": discoveryTool(t), "code": tc.caller}
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(registry), WithToolRoutes(tc.routes), WithActiveTools())
			for range result.FullStream() {
			}
			if tc.want != "" {
				require.ErrorContains(t, result.Err(), tc.want)
				assert.Zero(t, model.callCount)
			} else {
				require.NoError(t, result.Err())
				assert.Equal(t, 1, model.callCount)
			}
		})
	}
}

func TestToolSearch_CandidateFiltering(t *testing.T) {
	for _, tc := range []struct {
		name   string
		routes ToolRoutes
		active []string
		set    bool
		want   bool
	}{
		{name: "omitted", want: true}, {name: "explicit direct", routes: ToolRoutes{"search": {Direct: true}, "weather": {Direct: true}}, want: true},
		{name: "empty search route", routes: ToolRoutes{"search": {}}}, {name: "empty candidate route", routes: ToolRoutes{"weather": {}}},
		{name: "local to direct", routes: ToolRoutes{"search": {Callers: []string{"code"}}}}, {name: "direct to local", routes: ToolRoutes{"weather": {Callers: []string{"code"}}}},
		{name: "shared local", routes: ToolRoutes{"search": {Callers: []string{"code"}}, "weather": {Callers: []string{"code"}}}, want: true},
		{name: "distinct local", routes: ToolRoutes{"search": {Callers: []string{"code"}}, "weather": {Callers: []string{"other"}}}},
		{name: "direct plus local", routes: ToolRoutes{"search": {Direct: true, Callers: []string{"code"}}}, want: true},
		{name: "inactive caller", routes: ToolRoutes{"search": {Callers: []string{"code"}}, "weather": {Callers: []string{"code"}}}, active: []string{"search", "weather"}, set: true},
		{name: "excluded", active: []string{"search"}, set: true}, {name: "empty", active: []string{}, set: true}, {name: "unknown", active: []string{"missing"}, set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := ToolSet{"search": ToolSearch(), "weather": discoveryTool(t), "code": discoveryCaller(), "other": discoveryCaller()}
			state, err := newToolSearchState(registry, tc.routes)
			require.NoError(t, err)
			first := state.prepare(registry, tc.active, tc.set, nil)
			assert.NotContains(t, first, "weather")
			if search, ok := first["search"]; ok {
				matches := executeSearch(t, search, "weather")
				if tc.want {
					require.Len(t, matches, 1)
					assert.Equal(t, "weather", matches[0].Name)
				} else {
					assert.Empty(t, matches)
				}
			} else {
				assert.Empty(t, first)
			}
			assert.Equal(t, tc.want, state.prepare(registry, tc.active, tc.set, nil)["weather"].DeferLoading)
		})
	}
	t.Run("reactivation and repeat discovery", func(t *testing.T) {
		registry := ToolSet{"search": ToolSearch(), "weather": discoveryTool(t)}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		executeSearch(t, state.prepare(registry, nil, false, nil)["search"], "weather")
		assert.NotContains(t, state.prepare(registry, []string{"search"}, true, nil), "weather")
		restored := state.prepare(registry, nil, false, nil)
		assert.Contains(t, restored, "weather")
		assert.Len(t, executeSearch(t, restored["search"], "weather"), 1)
	})
	t.Run("no search", func(t *testing.T) {
		registry := ToolSet{"weather": discoveryTool(t)}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		assert.Empty(t, state.prepare(registry, nil, false, nil))
	})
}

func TestToolSearch_Ranking(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"name before description", "WEATHER", []string{"getWeather", "a", "b", "c", "d"}},
		{"duplicate terms", "weather weather WEATHER", []string{"getWeather", "a", "b", "c", "d"}},
		{"punctuation", ".*", []string{}}, {"whitespace", "  ", []string{}}, {"unrelated", "email", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := ToolSet{"search": ToolSearch(), "getWeather": {DeferLoading: true, Description: "Weather weather forecast"}}
			for _, name := range []string{"f", "e", "d", "c", "b", "a"} {
				registry[name] = Tool{DeferLoading: true, Description: "Weather forecast"}
			}
			state, err := newToolSearchState(registry, nil)
			require.NoError(t, err)
			first := state.prepare(registry, nil, false, nil)
			matches := executeSearch(t, first["search"], tc.query)
			names := make([]string, 0, len(matches))
			for _, match := range matches {
				names = append(names, match.Name)
			}
			assert.Equal(t, tc.want, names)
			next := state.prepare(registry, nil, false, nil)
			assert.Len(t, next, len(matches)+1)
			assert.Equal(t, []string{"search"}, slices.Sorted(maps.Keys(first)))
			assert.Equal(t, matches, executeSearch(t, next["search"], tc.query))
		})
	}
	t.Run("uneven duplicate terms", func(t *testing.T) {
		matches := searchDeferredTools([]ToolSearchCandidate{{Name: "alpha"}, {Name: "beta", Description: new("beta")}}, "alpha alpha beta", defaultToolSearchMaxResults)
		require.Len(t, matches, 2)
		assert.Equal(t, "beta", matches[0].Name)
		assert.Equal(t, "alpha", matches[1].Name)
	})
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"getWeather2Forecast", []string{"get", "weather2", "forecast"}},
		{"HTTPWeather", []string{"httpweather"}}, {"café_日本語_١٢Ⅷ", []string{"café", "日本語", "١٢ⅷ"}},
		{"ΟΣ", []string{"ος"}}, {"İSTANBUL", []string{"i", "stanbul"}}, {"aAB", []string{"a", "ab"}},
	} {
		t.Run(tc.input, func(t *testing.T) { assert.Equal(t, tc.want, tokenizeToolSearch(tc.input)) })
	}
}

func TestToolSearch_Options(t *testing.T) {
	for _, limit := range []int{1, 3, 5, 8, 20} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			search := ToolSearch(WithToolSearchMaxResults(limit))
			limitText := strconv.Itoa(limit)
			if limit == 5 {
				limitText = "five"
			}
			assert.Contains(t, search.Description, "Returns up to "+limitText+" matching tools.")
			search.Description = "Copied search"
			registry := ToolSet{"find": search, "defaultSearch": ToolSearch()}
			names := []string{"alpha", "beta", "delta", "eta", "gamma", "iota", "theta", "zeta"}
			for _, name := range names {
				registry[name] = Tool{DeferLoading: true, Description: "Weather forecast"}
			}
			state, err := newToolSearchState(registry, nil)
			require.NoError(t, err)
			first := state.prepare(registry, nil, false, nil)
			assert.Equal(t, "Copied search", first["find"].Description)
			matches := executeSearch(t, first["find"], "weather")
			next := state.prepare(registry, nil, false, nil)
			want := min(limit, len(names))
			require.Len(t, matches, want)
			for i, name := range names {
				_, discovered := next[name]
				assert.Equal(t, i < want, discovered, name)
				if i < want {
					assert.Equal(t, name, matches[i].Name)
				}
			}
			assert.Len(t, first, 2)
			assert.Len(t, executeSearch(t, next["defaultSearch"], "weather"), 5)
		})
	}
	t.Run("invalid inactive limits before model I/O", func(t *testing.T) {
		for _, limit := range []int{0, -1} {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				t.Error("model called with invalid search configuration")
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			tools := ToolSet{"badSearch": ToolSearch(WithToolSearchMaxResults(limit)), "other": {}}
			_, err := GenerateText(t.Context(), model, WithTools(tools), WithActiveTools("other"))
			require.ErrorContains(t, err, fmt.Sprintf(`search tool "badSearch" max results must be positive, got %d`, limit))
		}
	})
}

func TestToolSearch_CustomRanking(t *testing.T) {
	t.Run("custom limit above five", func(t *testing.T) {
		names := []string{"h", "g", "f", "e", "d", "c", "b", "a"}
		registry := ToolSet{"search": ToolSearch(WithToolSearchMaxResults(7), WithToolSearchFunc(func(context.Context, string, []ToolSearchCandidate) ([]string, error) {
			return names, nil
		}))}
		for _, name := range names {
			registry[name] = Tool{DeferLoading: true}
		}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		first := state.prepare(registry, nil, false, nil)
		matches := executeSearch(t, first["search"], "meteorology")
		got := make([]string, len(matches))
		for i, match := range matches {
			got[i] = match.Name
		}
		assert.Equal(t, names[:7], got)
		assert.Equal(t, []string{"search"}, slices.Sorted(maps.Keys(first)))
		assert.ElementsMatch(t, append([]string{"search"}, names[:7]...), slices.Collect(maps.Keys(state.prepare(registry, nil, false, nil))))
	})
	t.Run("detached descriptions and eligible ranked names", func(t *testing.T) {
		const query = "  Meteorology?!  "
		const stepDescription = "Current step description"
		search := ToolSearch(WithToolSearchMaxResults(2), WithToolSearchFunc(func(_ context.Context, q string, candidates []ToolSearchCandidate) ([]string, error) {
			assert.Equal(t, query, q)
			require.Equal(t, []ToolSearchCandidate{{Name: "absent"}, {Name: "contextual", Description: new(stepDescription)}, {Name: "empty", Description: new("")}}, candidates)
			*candidates[1].Description = "mutated"
			candidates[1].Name = "renamed"
			candidates = append(candidates, ToolSearchCandidate{Name: "invented"})
			return []string{candidates[3].Name, "ordinary", "search", "inactive", "directOnly", "otherOnly", "renamed", "empty", "empty", "contextual", "absent"}, nil
		}))
		assert.Contains(t, search.Description, "Search for tools matching a query. Returns up to 2 matching tools.")
		deferred := Tool{DeferLoading: true}
		registry := ToolSet{
			"search": search, "caller": discoveryCaller(), "other": discoveryCaller(), "ordinary": {},
			"absent": deferred, "inactive": deferred, "otherOnly": deferred, "directOnly": deferred,
			"contextual": {DeferLoading: true, Description: "static", DescriptionFunc: func(opts ToolDescriptionOptions) string { return opts.Context.(string) }},
			"empty":      {DeferLoading: true, Description: "static", DescriptionFunc: func(ToolDescriptionOptions) string { return "" }},
		}
		routes := ToolRoutes{}
		for _, name := range []string{"search", "absent", "inactive", "contextual", "empty"} {
			routes[name] = ToolRoute{Callers: []string{"caller"}}
		}
		routes["otherOnly"] = ToolRoute{Callers: []string{"other"}}
		state, err := newToolSearchState(registry, routes)
		require.NoError(t, err)
		active := []string{"search", "caller", "other", "ordinary", "contextual", "empty", "absent", "otherOnly", "directOnly"}
		first := state.prepare(registry, active, true, stepDescription)
		want := []ToolSearchCandidate{{Name: "empty", Description: new("")}, {Name: "contextual", Description: new(stepDescription)}}
		assert.Equal(t, want, executeSearch(t, first["search"], query))
		assert.Equal(t, []string{"caller", "ordinary", "other", "search"}, slices.Sorted(maps.Keys(first)))
		assert.Equal(t, []string{"caller", "contextual", "empty", "ordinary", "other", "search"}, slices.Sorted(maps.Keys(state.prepare(registry, nil, false, nil))))
		assert.Equal(t, want, executeSearch(t, state.prepare(registry, active, true, stepDescription)["search"], query))
	})
	rankErr := errors.New("ranker unavailable")
	for _, tc := range []struct {
		name string
		rank []string
		err  error
	}{
		{name: "empty results do not fall back"},
		{name: "failure discards partial ranking", rank: []string{"weather"}, err: rankErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := ToolSet{"weather": discoveryTool(t), "search": ToolSearch(WithToolSearchFunc(func(context.Context, string, []ToolSearchCandidate) ([]string, error) {
				return tc.rank, tc.err
			}))}
			calls := 0
			var nextPrompt []provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Equal(t, []string{"search"}, toolNames(opts.Tools))
				calls++
				if calls == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
				}
				nextPrompt = opts.Prompt
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result, err := GenerateText(t.Context(), model, WithTools(registry), WithStopWhen(StepCountIs(2)))
			require.NoError(t, err)
			require.Equal(t, 2, calls)
			step := result.Steps[0]
			if tc.err == nil {
				require.Len(t, step.ToolResults, 1)
				assert.JSONEq(t, `{"tools":[]}`, string(step.ToolResults[0].Output))
				return
			}
			assert.Empty(t, step.ToolResults)
			require.Len(t, step.Content, 2)
			switch toolErr := step.Content[1].(type) {
			case ToolErrorContent:
				assert.Equal(t, "c1", toolErr.ToolCallID)
				err, ok := toolErr.Error.(error)
				require.True(t, ok, "expected ranker error, got %T", toolErr.Error)
				assert.ErrorIs(t, err, rankErr)
				assert.Equal(t, map[string]*provider.ToolResultOutput{
					"c1": {Type: provider.ToolOutputErrorText, Text: err.Error()},
				}, promptToolOutputs(nextPrompt))
			default:
				require.IsType(t, ToolErrorContent{}, toolErr)
			}
		})
	}
}

type toolSearchObservedContext struct {
	context.Context
	observeErr func(error)
}

func (ctx toolSearchObservedContext) Err() error {
	err := ctx.Context.Err()
	ctx.observeErr(err)
	return err
}

func TestToolSearch_CustomRankingCancellation(t *testing.T) {
	t.Run("pre-canceled execution skips ranker", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		registry := ToolSet{"weather": discoveryTool(t), "search": ToolSearch(WithToolSearchFunc(func(context.Context, string, []ToolSearchCandidate) ([]string, error) {
			t.Error("ranker called after cancellation")
			return []string{"weather"}, nil
		}))}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		_, err = state.prepare(registry, nil, false, nil)["search"].Execute(ctx, json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, state.prepare(registry, nil, false, nil), "weather")
	})
	t.Run("canceled ranker cannot publish names", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		registry := ToolSet{"weather": discoveryTool(t), "search": ToolSearch(WithToolSearchFunc(func(execCtx context.Context, _ string, _ []ToolSearchCandidate) ([]string, error) {
			assert.NoError(t, execCtx.Err())
			cancel()
			assert.ErrorIs(t, execCtx.Err(), context.Canceled)
			return []string{"weather"}, nil
		}))}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		_, err = state.prepare(registry, nil, false, nil)["search"].Execute(ctx, json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, state.prepare(registry, nil, false, nil), "weather")
	})
	t.Run("canceled after ranking check cannot publish names", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ranked := false
		observed := toolSearchObservedContext{Context: ctx, observeErr: func(err error) {
			if ranked && err == nil {
				cancel()
			}
		}}
		registry := ToolSet{"weather": discoveryTool(t), "search": ToolSearch(WithToolSearchFunc(func(context.Context, string, []ToolSearchCandidate) ([]string, error) {
			ranked = true
			return []string{"weather"}, nil
		}))}
		state, err := newToolSearchState(registry, nil)
		require.NoError(t, err)
		output, err := state.prepare(registry, nil, false, nil)["search"].Execute(observed, json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
		assert.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, output)
		assert.NotContains(t, state.prepare(registry, nil, false, nil), "weather")
	})
}

func TestToolSearch_ConcurrentState(t *testing.T) {
	ranked := ToolSearch(WithToolSearchMaxResults(1), WithToolSearchFunc(func(_ context.Context, query string, _ []ToolSearchCandidate) ([]string, error) {
		return []string{query}, nil
	}))
	registry := ToolSet{"search": ranked, "otherSearch": ToolSearch(), "weather": {DeferLoading: true}, "stock": {DeferLoading: true}}
	state, err := newToolSearchState(registry, nil)
	require.NoError(t, err)
	first := state.prepare(registry, nil, false, nil)
	var wg sync.WaitGroup
	for _, name := range []string{"weather", "stock"} {
		wg.Go(func() { executeSearch(t, first["search"], name); executeSearch(t, first["otherSearch"], name) })
	}
	wg.Wait()
	assert.Len(t, first, 2)
	assert.Len(t, state.prepare(registry, nil, false, nil), 4)
	for range 8 {
		wg.Go(func() {
			own, err := newToolSearchState(registry, nil)
			assert.NoError(t, err)
			prepared := own.prepare(registry, nil, false, nil)
			assert.Len(t, prepared, 2)
			executeSearch(t, prepared["search"], "weather")
			assert.Len(t, own.prepare(registry, nil, false, nil), 3)
		})
	}
	wg.Wait()
	_, err = registry["search"].Execute(t.Context(), json.RawMessage(`{"query":"weather"}`), ToolExecutionOptions{})
	assert.Error(t, err)
	t.Run("callbacks outside lock", func(t *testing.T) {
		registry := ToolSet{"search": ToolSearch()}
		var state *toolSearchState
		registry["weather"] = Tool{DeferLoading: true, DescriptionFunc: func(ToolDescriptionOptions) string { state.prepare(registry, nil, false, nil); return "weather" }}
		state, err = newToolSearchState(registry, nil)
		require.NoError(t, err)
		assert.Len(t, executeSearch(t, state.prepare(registry, nil, false, nil)["search"], "weather"), 1)
	})
}

func discoveryParts(calls ...provider.StreamPart) <-chan provider.StreamPart {
	stream := make(chan provider.StreamPart, len(calls)+1)
	for _, call := range calls {
		stream <- call
	}
	stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
	close(stream)
	return stream
}

func discoveryCall(id, name, input string) provider.StreamPart {
	return provider.StreamPart{Type: provider.PartToolCall, ToolCallID: id, ToolName: name, Input: input}
}

func TestStreamText_DeferredToolDiscovery(t *testing.T) {
	t.Run("early rejection and next step", func(t *testing.T) {
		runs := 0
		callbacks := 0
		weather := discoveryTool(t)
		weather.Execute = func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			runs++
			return json.RawMessage(`"sunny"`), nil
		}
		weather.OnInputAvailable = func(json.RawMessage, ToolExecutionOptions) { callbacks++ }
		var requests []provider.CallOptions
		model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
			step := len(requests)
			requests = append(requests, opts)
			switch step {
			case 0:
				return &provider.StreamResult{Stream: discoveryParts(discoveryCall("s", "search", `{"query":"weather"}`), discoveryCall("early", "weather", `{}`))}, nil
			case 1:
				assert.Zero(t, runs)
				assert.Zero(t, callbacks)
				return &provider.StreamResult{Stream: discoveryParts(discoveryCall("w", "weather", `{}`))}, nil
			default:
				return &provider.StreamResult{Stream: textStreamParts("sunny")}, nil
			}
		}}
		result := StreamText(t.Context(), model, WithTools(ToolSet{"search": ToolSearch(), "weather": weather, "unrelated": {DeferLoading: true}}), WithModelMessages(provider.UserText("weather")), WithStopWhen(StepCountIs(3)))
		var chunks []UIMessageChunk
		for chunk := range result.ToUIMessageStream() {
			chunks = append(chunks, chunk)
		}
		require.NoError(t, result.Err())
		require.Len(t, requests, 3)
		assert.Equal(t, []string{"search"}, toolNames(requests[0].Tools))
		assert.Equal(t, []string{"search", "weather"}, toolNames(requests[1].Tools))
		assert.Equal(t, requests[0].Tools[0], requests[1].Tools[0])
		assert.Equal(t, 1, runs)
		assert.Equal(t, 1, callbacks)
		for _, request := range requests {
			assert.NotContains(t, marshalJSON(t, request), "unrelated")
			count := 0
			for _, msg := range request.Prompt {
				if msg.Role == provider.RoleUser {
					count++
				}
			}
			assert.Equal(t, 1, count)
		}
		errors := 0
		for _, chunk := range chunks {
			if chunk.ToolCallID == "early" {
				if chunk.Type == ChunkToolInputError || chunk.Type == ChunkToolOutputError {
					errors++
					assert.Nil(t, chunk.Dynamic)
				}
			}
		}
		assert.Equal(t, 1, errors)
	})
	for _, tc := range []struct {
		name string
		opts []StreamOption
		want [][]string
	}{
		{name: "default one step", want: [][]string{{"search"}}},
		{name: "empty", opts: []StreamOption{WithActiveTools()}, want: [][]string{nil}},
		{name: "reactivation", opts: []StreamOption{WithStopWhen(StepCountIs(3)), WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			if state.StepNumber == 1 {
				return &PrepareStepResult{ActiveTools: []string{"search"}}, nil
			}
			return nil, nil
		})}, want: [][]string{{"search"}, {"search"}, {"search", "weather"}}},
		{name: "empty step", opts: []StreamOption{WithStopWhen(StepCountIs(3)), WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			if state.StepNumber == 1 {
				return &PrepareStepResult{ActiveTools: []string{}}, nil
			}
			return nil, nil
		})}, want: [][]string{{"search"}, nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen [][]string
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				seen = append(seen, toolNames(opts.Tools))
				if len(seen) < 3 && len(opts.Tools) > 0 {
					return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
				}
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			opts := append([]StreamOption{WithTools(ToolSet{"search": ToolSearch(), "weather": discoveryTool(t)})}, tc.opts...)
			result := StreamText(t.Context(), model, opts...)
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			assert.Equal(t, tc.want, seen)
		})
	}
}

func TestToolSearch_StreamingInputClassification(t *testing.T) {
	for _, tc := range []struct {
		name        string
		toolType    UserToolType
		wantDynamic *bool
	}{
		{name: "static", toolType: UserToolFunction},
		{name: "dynamic", toolType: UserToolDynamic, wantDynamic: new(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callbacks := 0
			weather := discoveryTool(t)
			weather.Type = tc.toolType
			weather.OnInputStart = func(ToolExecutionOptions) { callbacks++ }
			weather.OnInputDelta = func(string, ToolExecutionOptions) { callbacks++ }
			weather.OnInputAvailable = func(json.RawMessage, ToolExecutionOptions) { callbacks++ }
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: discoveryParts(
					provider.StreamPart{Type: provider.PartToolInputStart, ID: "early", ToolName: "weather"},
					provider.StreamPart{Type: provider.PartToolInputDelta, ID: "early", Delta: `{}`},
					discoveryCall("early", "weather", `{}`),
				)}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"weather": weather}))
			seen := 0
			for chunk := range result.ToUIMessageStream() {
				switch chunk.Type {
				case ChunkToolInputStart, ChunkToolInputError, ChunkToolOutputError:
					seen++
					assert.Equal(t, tc.wantDynamic, chunk.Dynamic)
				}
			}
			require.NoError(t, result.Err())
			assert.Equal(t, 2, seen)
			assert.Zero(t, callbacks)
		})
	}
}

func TestToolSearch_SiblingExecutions(t *testing.T) {
	calls := 0
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		calls++
		if calls == 1 {
			assert.Equal(t, []string{"otherSearch", "search"}, toolNames(opts.Tools))
			return &provider.StreamResult{Stream: discoveryParts(discoveryCall("s1", "search", `{"query":"weather"}`), discoveryCall("s2", "otherSearch", `{"query":"stock"}`))}, nil
		}
		assert.Equal(t, []string{"otherSearch", "search", "stock", "weather"}, toolNames(opts.Tools))
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	result := StreamText(t.Context(), model, WithTools(ToolSet{"search": ToolSearch(), "otherSearch": ToolSearch(), "weather": {DeferLoading: true}, "stock": {DeferLoading: true}}), WithStopWhen(StepCountIs(2)))
	for range result.FullStream() {
	}
	require.NoError(t, result.Err())
	assert.Equal(t, 2, calls)
	require.Len(t, result.Steps()[0].ToolResults, 2)
}

func TestToolSearch_ProviderLifecycle(t *testing.T) {
	executed := false
	tools := ToolSet{"search": ToolSearch(), "web": {Type: UserToolProvider, ID: "test.web", Args: map[string]json.RawMessage{"a": json.RawMessage(`true`)}, DeferLoading: true, Description: "web", Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		executed = true
		return nil, nil
	}}}
	var seen [][]provider.Tool
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		seen = append(seen, opts.Tools)
		if len(seen) == 1 {
			return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"web"}`)}, nil
		}
		call := discoveryCall("w", "web", `{}`)
		call.ProviderExecuted = true
		unknown := discoveryCall("u", "unknown", `{}`)
		unknown.ProviderExecuted = true
		unknown.Dynamic = new(true)
		return &provider.StreamResult{Stream: discoveryParts(call, unknown)}, nil
	}}
	result := StreamText(t.Context(), model, WithTools(tools), WithStopWhen(StepCountIs(2)))
	for range result.FullStream() {
	}
	require.NoError(t, result.Err())
	require.Len(t, seen, 2)
	require.Len(t, seen[1], 2)
	assert.Equal(t, provider.ToolTypeProvider, seen[1][1].Type)
	assert.Equal(t, "test.web", seen[1][1].ID)
	assert.Equal(t, tools["web"].Args, seen[1][1].Args)
	assert.False(t, executed)
	steps := result.Steps()
	require.Len(t, steps, 2)
	require.Len(t, steps[1].ToolCalls, 2)
	assert.Equal(t, new(true), steps[1].ToolCalls[1].Dynamic)
}

func TestToolSearch_IndependentGenerations(t *testing.T) {
	searchStarted, otherStarted, searchFinished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ranked := ToolSearch(WithToolSearchFunc(func(_ context.Context, _ string, _ []ToolSearchCandidate) ([]string, error) {
		return []string{"weather"}, nil
	}))
	registry := ToolSet{"search": ranked, "weather": discoveryTool(t), "idle": {Execute: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
		select {
		case <-searchFinished:
			return json.RawMessage(`"done"`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}}
	searchCalls, otherCalls := 0, 0
	searchModel := &mockModel{streamFunc: func(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		searchCalls++
		if searchCalls == 1 {
			assert.Equal(t, []string{"idle", "search"}, toolNames(opts.Tools))
			close(searchStarted)
			select {
			case <-otherStarted:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
		}
		assert.Equal(t, []string{"idle", "search", "weather"}, toolNames(opts.Tools))
		close(searchFinished)
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	otherModel := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		otherCalls++
		assert.Equal(t, []string{"idle", "search"}, toolNames(opts.Tools))
		if otherCalls == 1 {
			close(otherStarted)
			return &provider.StreamResult{Stream: toolCallStreamParts("idle", `{}`)}, nil
		}
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	searchResult := StreamText(t.Context(), searchModel, WithTools(registry), WithStopWhen(StepCountIs(2)))
	<-searchStarted
	otherResult := StreamText(t.Context(), otherModel, WithTools(registry), WithStopWhen(StepCountIs(2)))
	for range searchResult.FullStream() {
	}
	for range otherResult.FullStream() {
	}
	require.NoError(t, searchResult.Err())
	require.NoError(t, otherResult.Err())
	assert.Equal(t, 2, searchCalls)
	assert.Equal(t, 2, otherCalls)
	assert.NotNil(t, registry["weather"].Execute)
}

func TestToolSearch_InvalidInputDoesNotDiscover(t *testing.T) {
	for _, input := range []string{`{"query":""}`, `{"query":"weather","extra":true}`, `{"query":1}`} {
		t.Run(input, func(t *testing.T) {
			calls := 0
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Equal(t, []string{"search"}, toolNames(opts.Tools))
				calls++
				if calls == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("search", input)}, nil
				}
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"search": ToolSearch(), "weather": discoveryTool(t)}), WithStopWhen(StepCountIs(2)))
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			require.NotEmpty(t, result.Steps()[0].ToolCalls)
			assert.True(t, result.Steps()[0].ToolCalls[0].Invalid)
		})
	}
}

func TestToolCallers_DeferredDiscovery(t *testing.T) {
	for _, route := range []string{"direct", "nested", "nested ranked"} {
		nested := route != "direct"
		for _, mode := range []string{"stream", "generate", "agent stream", "agent generate"} {
			t.Run(mode+"/"+route, func(t *testing.T) {
				calls := 0
				runs := 0
				sameStepUnavailable := false
				var bindings [][]string
				weather := discoveryTool(t)
				weather.Execute = func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					runs++
					return json.RawMessage(`"sunny"`), nil
				}
				weather.NeedsApproval = ApprovalRequired()
				search := ToolSearch()
				query := "weather"
				if route == "nested ranked" {
					query = "meteorology"
					search = ToolSearch(WithToolSearchFunc(func(context.Context, string, []ToolSearchCandidate) ([]string, error) {
						return []string{"weather"}, nil
					}))
				}
				tools := ToolSet{"search": search, "weather": weather, "unrelated": {DeferLoading: true}}
				routes := ToolRoutes(nil)
				if nested {
					callerSchema := testMustSchema(t, `{"type":"object","properties":{"name":{"type":"string"},"input":{"type":"object"}},"required":["name","input"],"additionalProperties":false}`)
					tools["code"] = Tool{Description: "stable", InputSchema: callerSchema, Caller: &ToolCaller{Type: ToolCallerLocal,
						Bind: func(registry ToolSet) Tool {
							bindings = append(bindings, slices.Sorted(maps.Keys(registry)))
							return Tool{Description: "bound", InputSchema: callerSchema, Execute: func(ctx context.Context, input json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
								var call struct {
									Name  string
									Input json.RawMessage
								}
								if err := json.Unmarshal(input, &call); err != nil {
									return nil, err
								}
								tool, ok := registry[call.Name]
								if !ok {
									return nil, fmt.Errorf("unavailable nested tool %q", call.Name)
								}
								result, err := tool.Execute(ctx, call.Input, opts)
								if call.Name == "search" {
									_, present := registry["weather"]
									sameStepUnavailable = !present
								}
								return result, err
							}}
						},
						PrepareModelMessage: func(registry ToolSet) *string {
							msg := "Catalog: " + strings.Join(slices.Sorted(maps.Keys(registry)), ", ")
							return &msg
						},
					}}
					routes = ToolRoutes{"search": {Callers: []string{"code"}}, "weather": {Callers: []string{"code"}}, "unrelated": {Callers: []string{"code"}}}
				}
				var definitions []provider.Tool
				model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
					calls++
					assert.NotContains(t, marshalJSON(t, opts), "unrelated")
					if nested {
						assert.Equal(t, []string{"code"}, toolNames(opts.Tools))
						assert.Equal(t, "stable", opts.Tools[0].Description)
						if calls == 1 {
							definitions = opts.Tools
							assert.NotContains(t, marshalJSON(t, opts.Prompt), "weather")
						} else {
							assert.Equal(t, definitions, opts.Tools)
							assert.Contains(t, marshalJSON(t, opts.Prompt), "Catalog: search, weather")
							assert.Equal(t, 1, strings.Count(marshalJSON(t, opts.Prompt), "Catalog: search, weather"))
						}
					} else {
						if calls == 1 {
							assert.Equal(t, []string{"search"}, toolNames(opts.Tools))
						} else {
							assert.Equal(t, []string{"search", "weather"}, toolNames(opts.Tools))
						}
					}
					switch calls {
					case 1:
						if nested {
							return &provider.StreamResult{Stream: discoveryParts(
								discoveryCall("nested-search", "code", fmt.Sprintf(`{"name":"search","input":{"query":%q}}`, query)),
								discoveryCall("nested-early", "code", `{"name":"weather","input":{}}`),
							)}, nil
						}
						return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
					case 2:
						assert.Zero(t, runs)
						if nested {
							return &provider.StreamResult{Stream: toolCallStreamParts("code", `{"name":"weather","input":{}}`)}, nil
						}
						return &provider.StreamResult{Stream: toolCallStreamParts("weather", `{}`)}, nil
					default:
						return &provider.StreamResult{Stream: textStreamParts("sunny")}, nil
					}
				}}
				shared := []Option{WithTools(tools), WithToolRoutes(routes), WithStopWhen(StepCountIs(3)), WithToolApproval(ToolApprovalMap{"weather": ApprovalPolicy(ToolApprovalApproved)})}
				opts := make([]StreamOption, 0, len(shared))
				generateOpts := make([]GenerateOption, 0, len(shared)+1)
				for _, opt := range shared {
					opts = append(opts, opt)
					generateOpts = append(generateOpts, opt)
				}
				var text string
				switch mode {
				case "stream":
					result := StreamText(t.Context(), model, append(opts, WithModelMessages(provider.UserText("Find the forecast.")))...)
					for range result.FullStream() {
					}
					require.NoError(t, result.Err())
					text = result.Text()
				case "generate":
					generateOpts = append(generateOpts, WithModelMessages(provider.UserText("Find the forecast.")))
					result, err := GenerateText(t.Context(), model, generateOpts...)
					require.NoError(t, err)
					text = result.Text
				case "agent stream":
					agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(opts...))
					result := agent.Stream(t.Context(), WithAgentPrompt("Find the forecast."))
					for range result.FullStream() {
					}
					require.NoError(t, result.Err())
					text = result.Text()
				case "agent generate":
					agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(opts...))
					result, err := agent.Generate(t.Context(), WithAgentPrompt("Find the forecast."))
					require.NoError(t, err)
					text = result.Text
				}
				assert.Equal(t, "sunny", text)
				assert.Equal(t, 1, runs)
				assert.Equal(t, 3, calls)
				if nested {
					assert.True(t, sameStepUnavailable)
					assert.Equal(t, [][]string{{"search"}, {"search", "weather"}, {"search", "weather"}}, bindings)
				}
			})
		}
	}
}

func TestToolCallers_ContextDescriptions(t *testing.T) {
	for _, announcement := range []bool{false, true} {
		t.Run(fmt.Sprintf("announcement=%t", announcement), func(t *testing.T) {
			calls := 0
			resolutions := 0
			callee := Tool{Description: "static", DescriptionFunc: func(opts ToolDescriptionOptions) string { resolutions++; return opts.Context.(string) }}
			caller := Tool{Description: "original", Caller: &ToolCaller{Type: ToolCallerLocal, Bind: func(registry ToolSet) Tool {
				assert.Equal(t, "current", registry["callee"].Description)
				assert.Nil(t, registry["callee"].DescriptionFunc)
				return Tool{DescriptionFunc: func(opts ToolDescriptionOptions) string { return "bound " + opts.Context.(string) }}
			}}}
			if announcement {
				caller.Caller.PrepareModelMessage = func(registry ToolSet) *string {
					assert.Equal(t, "current", registry["callee"].Description)
					msg := registry["callee"].Description
					return &msg
				}
			}
			registry := ToolSet{"callee": callee, "code": caller}
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				calls++
				if announcement {
					assert.Equal(t, "original", opts.Tools[0].Description)
				} else {
					assert.Equal(t, "bound current", opts.Tools[0].Description)
				}
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(registry), WithToolRoutes(ToolRoutes{"callee": {Callers: []string{"code"}}}), WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) { return &PrepareStepResult{Context: "current"}, nil }))
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			assert.Equal(t, 1, calls)
			assert.Equal(t, 1, resolutions)
			assert.NotNil(t, registry["callee"].DescriptionFunc)
			assert.Equal(t, "static", registry["callee"].Description)
			first, err := FingerprintTools(registry)
			require.NoError(t, err)
			changed := maps.Clone(registry)
			tool := changed["callee"]
			tool.DescriptionFunc = func(ToolDescriptionOptions) string { return "different" }
			changed["callee"] = tool
			second, err := FingerprintTools(changed)
			require.NoError(t, err)
			assert.Equal(t, first, second)
		})
	}
	t.Run("agent context override", func(t *testing.T) {
		calls := 0
		tools := ToolSet{"search": ToolSearch(), "weather": {DeferLoading: true, DescriptionFunc: func(opts ToolDescriptionOptions) string {
			assert.Equal(t, "meteorology", opts.Context)
			return opts.Context.(string)
		}}}
		model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
			calls++
			if calls == 1 {
				return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"meteorology"}`)}, nil
			}
			require.Len(t, opts.Tools, 2)
			assert.Equal(t, "meteorology", opts.Tools[1].Description)
			return &provider.StreamResult{Stream: textStreamParts("done")}, nil
		}}
		agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithTools(tools), WithStopWhen(StepCountIs(2))), WithToolLoopAgentRuntimeContext("default"))
		result := agent.Stream(t.Context(), WithAgentRuntimeContext("meteorology"))
		for range result.FullStream() {
		}
		require.NoError(t, result.Err())
		assert.Equal(t, 2, calls)
	})
}

func TestToolSearch_ApprovalLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        ToolApprovalStatus
		wantDiscovery bool
		wantCalls     int
	}{
		{"pending", ToolApprovalUserApproval, false, 1}, {"denied", ToolApprovalDenied, false, 2}, {"automatic", ToolApprovalApproved, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			search := ToolSearch()
			search.NeedsApproval = ApprovalRequired()
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				calls++
				if calls == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
				}
				names := []string{"search"}
				if tc.wantDiscovery {
					names = append(names, "weather")
				}
				assert.Equal(t, names, toolNames(opts.Tools))
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"search": search, "weather": discoveryTool(t)}), WithStopWhen(StepCountIs(2)), WithToolApproval(ToolApprovalMap{"search": ApprovalPolicy(tc.status)}))
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			assert.Equal(t, tc.wantCalls, calls)
			if tc.wantDiscovery {
				require.Len(t, result.Steps()[0].ToolResults, 1)
				assert.JSONEq(t, `{"tools":[{"name":"weather","description":"Weather forecast"}]}`, string(result.Steps()[0].ToolResults[0].Output))
			}
		})
	}
	for _, tc := range []struct {
		name     string
		status   ToolApprovalStatus
		invalid  bool
		wantRuns int
	}{
		{"deferred pending", ToolApprovalUserApproval, false, 0}, {"deferred denied", ToolApprovalDenied, false, 0}, {"deferred approved", ToolApprovalApproved, false, 1}, {"deferred validation", ToolApprovalApproved, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := 0
			calls := 0
			weather := discoveryTool(t)
			weather.NeedsApproval = ApprovalRequired()
			weather.Execute = func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				runs++
				return json.RawMessage(`"sunny"`), nil
			}
			if tc.invalid {
				weather.ValidateInput = func(json.RawMessage) error { return errors.New("invalid weather request") }
			}
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				calls++
				if calls == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
				}
				return &provider.StreamResult{Stream: toolCallStreamParts("weather", `{}`)}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"search": ToolSearch(), "weather": weather}), WithStopWhen(StepCountIs(2)), WithToolApproval(ToolApprovalMap{"weather": ApprovalPolicy(tc.status)}))
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			assert.Equal(t, tc.wantRuns, runs)
			if tc.invalid {
				assert.True(t, result.Steps()[1].ToolCalls[0].Invalid)
			}
		})
	}
}

func TestToolSearch_HistoricalApproval(t *testing.T) {
	for _, tc := range []struct {
		name, target   string
		status         ToolApprovalStatus
		signatureValid bool
		wantRuns       int
	}{
		{"search", "search", ToolApprovalNotApplicable, true, 0}, {"callee", "weather", ToolApprovalNotApplicable, true, 1}, {"policy denied", "weather", ToolApprovalDenied, true, 0}, {"signature rejected", "weather", ToolApprovalNotApplicable, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := json.RawMessage(`{}`)
			if tc.target == "search" {
				input = json.RawMessage(`{"query":"weather"}`)
			}
			signature, err := signToolApproval([]byte("secret"), "approval", "history", tc.target, input)
			require.NoError(t, err)
			if !tc.signatureValid {
				signature = "invalid"
			}
			runs := 0
			weather := discoveryTool(t)
			weather.Execute = func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				runs++
				return json.RawMessage(`"sunny"`), nil
			}
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Equal(t, []string{"search"}, toolNames(opts.Tools))
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"search": ToolSearch(), "weather": weather}), WithToolApprovalSecret("secret"), WithToolApproval(ToolApprovalMap{tc.target: ApprovalPolicy(tc.status)}), WithModelMessages(
				provider.NewAssistantMessage(provider.ToolCallPart("history", tc.target, input), provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "approval", ToolCallID: "history", ToolName: tc.target, Signature: signature}),
				provider.NewToolMessage(provider.ToolApprovalResponsePart("approval", true, "")),
			))
			var errorsSeen []StreamToolError
			for part := range result.FullStream() {
				if err, ok := part.(StreamToolError); ok {
					errorsSeen = append(errorsSeen, err)
				}
			}
			assert.Equal(t, tc.wantRuns, runs)
			if !tc.signatureValid {
				require.ErrorContains(t, result.Err(), "invalid signature")
				assert.Zero(t, model.callCount)
			} else {
				require.NoError(t, result.Err())
				assert.Equal(t, 1, model.callCount)
				if tc.target == "search" {
					require.Len(t, errorsSeen, 1)
					assert.ErrorContains(t, errorsSeen[0].Error, "must be bound")
				}
			}
		})
	}
}

func TestToolSearch_Cancellation(t *testing.T) {
	for _, mode := range []string{"after completed search", "during search", "during custom ranking", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			aborted := false
			weather := discoveryTool(t)
			if mode == "during search" {
				weather.DescriptionFunc = func(ToolDescriptionOptions) string { cancel(); <-ctx.Done(); return "weather" }
			}
			registry := ToolSet{"search": ToolSearch(), "weather": weather}
			if mode == "during custom ranking" {
				registry["search"] = ToolSearch(WithToolSearchFunc(func(ctx context.Context, _ string, _ []ToolSearchCandidate) ([]string, error) {
					cancel()
					assert.ErrorIs(t, ctx.Err(), context.Canceled)
					return []string{"weather"}, nil
				}))
			}
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				calls++
				if mode == "timeout" {
					return &provider.StreamResult{Stream: discoveryParts(discoveryCall("s", "search", `{"query":"weather"}`), discoveryCall("wait", "wait", `{}`))}, nil
				}
				return &provider.StreamResult{Stream: toolCallStreamParts("search", `{"query":"weather"}`)}, nil
			}}
			options := []StreamOption{WithTools(registry), WithStopWhen(StepCountIs(3)), OnAbort(func(OnAbortState) { aborted = true }), OnChunk(func(state OnChunkState) {
				if result, ok := state.Chunk.(StreamToolResult); ok && result.ToolName == "search" && mode == "after completed search" {
					cancel()
				}
			})}
			if mode == "timeout" {
				registry["wait"] = Tool{Execute: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				}}
				options = append(options, WithTimeout(TimeoutConfig{Total: 25 * time.Millisecond}))
			}
			result := StreamText(ctx, model, options...)
			for range result.FullStream() {
			}
			assert.Equal(t, 1, calls)
			assert.True(t, aborted)
			laterModel := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Contains(t, toolNames(opts.Tools), "search")
				assert.NotContains(t, toolNames(opts.Tools), "weather")
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}}
			later := StreamText(t.Context(), laterModel, WithTools(registry))
			for range later.FullStream() {
			}
			require.NoError(t, later.Err())
		})
	}
}

func TestToolSearch_ProviderDrivenUIClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		toolType UserToolType
		unknown  bool
	}{
		{name: "static", toolType: UserToolFunction},
		{name: "provider", toolType: UserToolProvider},
		{name: "unknown dynamic", unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localCalls := 0
			tool := Tool{Type: tc.toolType, ID: "test.weather", DeferLoading: true,
				InputSchema:   testMustSchema(t, `{"type":"object","properties":{"secret":{"type":"string"}},"required":["secret"]}`),
				ValidateInput: func(json.RawMessage) error { localCalls++; return nil },
				Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					localCalls++
					return json.RawMessage(`"local"`), nil
				},
				NeedsApproval:    ApprovalRequired(),
				OnInputStart:     func(ToolExecutionOptions) { localCalls++ },
				OnInputDelta:     func(string, ToolExecutionOptions) { localCalls++ },
				OnInputAvailable: func(json.RawMessage, ToolExecutionOptions) { localCalls++ },
			}
			registry := ToolSet{"weather": tool}
			var dynamic *bool
			if tc.unknown {
				registry = ToolSet{"unrelated": {DeferLoading: true}}
				dynamic = new(true)
			}
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: discoveryParts(
					provider.StreamPart{Type: provider.PartToolInputStart, ID: "provider", ToolName: "weather", ProviderExecuted: true, Dynamic: new(true)},
					provider.StreamPart{Type: provider.PartToolInputDelta, ID: "provider", Delta: `{}`},
					provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "provider", ToolName: "weather", Input: `{}`, ProviderExecuted: true, Dynamic: new(true)},
					provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "provider", ToolName: "weather", Result: json.RawMessage(`"sunny"`), ProviderExecuted: true, Dynamic: dynamic},
				)}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(registry))
			seen := 0
			for chunk := range result.ToUIMessageStream() {
				switch chunk.Type {
				case ChunkToolInputStart, ChunkToolInputAvailable, ChunkToolOutputAvailable:
					seen++
					assert.Equal(t, dynamic, chunk.Dynamic)
					assert.True(t, chunk.ProviderExecuted)
				}
			}
			require.NoError(t, result.Err())
			assert.Equal(t, 3, seen)
			assert.Zero(t, localCalls)
			require.Len(t, result.ToolCalls(), 1)
			assert.Equal(t, new(true), result.ToolCalls()[0].Dynamic)
		})
	}
}

func TestToolSearch_InactiveDescriptions(t *testing.T) {
	for _, routes := range []ToolRoutes{nil, {}} {
		for _, active := range [][]string{{"active"}, {}} {
			t.Run(marshalJSON(t, routes)+"/"+marshalJSON(t, active), func(t *testing.T) {
				activeCalls, inactiveCalls, executions := 0, 0, 0
				registry := ToolSet{
					"active": {DescriptionFunc: func(ToolDescriptionOptions) string { activeCalls++; return "active description" }},
					"inactive": {DescriptionFunc: func(ToolDescriptionOptions) string { inactiveCalls++; return "inactive description" }, Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						executions++
						return json.RawMessage(`"done"`), nil
					}},
				}
				model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
					assert.ElementsMatch(t, active, toolNames(opts.Tools))
					if len(active) > 0 {
						assert.Equal(t, "active description", opts.Tools[0].Description)
					}
					return &provider.StreamResult{Stream: toolCallStreamParts("inactive", `{}`)}, nil
				}}
				result := StreamText(t.Context(), model, WithTools(registry), WithToolRoutes(routes), WithActiveTools(active...))
				for range result.FullStream() {
				}
				require.NoError(t, result.Err())
				assert.Equal(t, len(active), activeCalls)
				assert.Zero(t, inactiveCalls)
				assert.Zero(t, executions)
			})
		}
	}
}

func BenchmarkToolSearch_PrepareActiveTools(b *testing.B) {
	for _, size := range []int{100, 1000, 10000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			tools := make(ToolSet, size)
			active := make([]string, size)
			for i := range size {
				active[i] = "tool" + strconv.Itoa(i)
				tools[active[i]] = Tool{DeferLoading: true}
			}
			state, err := newToolSearchState(tools, nil)
			require.NoError(b, err)
			b.ReportAllocs()
			for b.Loop() {
				state.prepare(tools, active, true, nil)
			}
		})
	}
}
