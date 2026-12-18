package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestResponses_OfficialGoClientThroughTheHost(t *testing.T) {
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, shippedOptions())
	native := newFakeAnthropic(t)
	useNativeAnthropic(t, native)
	code, document := sendObject(t, context.Background(), http.MethodPost, catalogURL(h.server.URL, ""), h.serviceToken(t, testInternalService), teamCatalog(t, "claude-sonnet-4-6", map[string]any{"claude": map[string]any{"create": routeCatalogKey}}))
	require.Equal(t, http.StatusCreated, code, document)
	token := h.host.AddServiceAccount("responses-client", testNamespace)

	const headerSentinel = "inbound-header-sentinel"
	anonymous := session(h.host.AddSession(types.TypeAnonymous, "responses-anonymous", testNamespace))
	for _, route := range []struct {
		name, base, model, otherModel string
		label, nativeModel, nativeKey string
		provider, otherProvider       *fakeAnthropic
	}{
		{"namespace", h.url("v1/"), "public", "team", routeResponses, "backend-private", providerSecret, h.anthropic, native},
		{"catalog", h.catalogURL("v1/"), "team", "public", routeCatalogResponses, "claude-sonnet-4-6", routeCatalogKey, native, h.anthropic},
	} {
		t.Run(route.name, func(t *testing.T) {
			client := openai.NewClient(option.WithBaseURL(route.base), option.WithAPIKey(token), option.WithMaxRetries(0),
				option.WithHeader("X-Api-Key", headerSentinel), option.WithHeader("X-Inbound-Private", headerSentinel))
			params := responses.ResponseNewParams{
				Model:           route.model,
				Input:           responses.ResponseNewParamsInputUnion{OfString: openai.String("hi")},
				Store:           openai.Bool(false),
				MaxOutputTokens: openai.Int(16),
			}

			before, otherBefore := route.provider.requests.Load(), route.otherProvider.requests.Load()
			observations := func() int {
				return strings.Count(h.logs.String(), `"msg":"http request completed","route":"`+route.label+`"`)
			}
			observed := observations()
			got, err := client.Responses.New(t.Context(), params)
			require.NoError(t, err)
			assert.Equal(t, "completed", string(got.Status))
			assert.Equal(t, "hello", got.OutputText())
			require.Equal(t, before+1, route.provider.requests.Load())
			assert.Equal(t, otherBefore, route.otherProvider.requests.Load())
			assert.Equal(t, observed+1, observations())

			stream := client.Responses.NewStreaming(t.Context(), params)
			var text string
			var completed bool
			for stream.Next() {
				switch event := stream.Current().AsAny().(type) {
				case responses.ResponseTextDeltaEvent:
					text += event.Delta
				case responses.ResponseCompletedEvent:
					completed = true
				}
			}
			require.NoError(t, stream.Err())
			assert.True(t, completed)
			assert.Equal(t, "firstsecond", text)
			require.Equal(t, before+2, route.provider.requests.Load())
			assert.Equal(t, otherBefore, route.otherProvider.requests.Load())

			keys, bodies := route.provider.nativeCalls()
			assert.Equal(t, []string{route.nativeKey, route.nativeKey}, keys[before:])
			for i, body := range bodies[before:] {
				var call struct {
					Model     string `json:"model"`
					Stream    bool   `json:"stream"`
					MaxTokens int    `json:"max_tokens"`
				}
				require.NoError(t, json.Unmarshal([]byte(body), &call))
				assert.Equal(t, route.nativeModel, call.Model)
				assert.Equal(t, i == 1, call.Stream)
				assert.Equal(t, 16, call.MaxTokens)
			}
			for _, value := range route.provider.recorded() {
				assert.NotContains(t, value, token)
				assert.NotContains(t, value, headerSentinel)
			}
			assert.Equal(t, observed+2, observations())

			_, err = client.Responses.New(t.Context(), responses.ResponseNewParams{Model: route.model, Input: params.Input})
			var apiErr *openai.Error
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			assert.Equal(t, "invalid_request", apiErr.Code)
			assert.Equal(t, "store", apiErr.Param)
			assert.Equal(t, before+2, route.provider.requests.Load())
			assert.Equal(t, otherBefore, route.otherProvider.requests.Load())

			t.Run("refusals", func(t *testing.T) {
				checkResponsesRefusals(t, h, route.base+"responses", route.model, route.otherModel, bearer(token), anonymous,
					func(t *testing.T) {
						assert.Equal(t, before+2, route.provider.requests.Load())
						assert.Equal(t, otherBefore, route.otherProvider.requests.Load())
					})
			})
		})
	}
}

func checkResponsesRefusals(t *testing.T, h *harness, url, model, otherModel string, accepted, refused credential, checkNoAttempts func(*testing.T)) {
	t.Helper()
	for _, tc := range []struct {
		name, query, media, fields, param string
		auth                              credential
		otherModel, store                 bool
		status                            int
	}{
		{name: "refused caller", auth: refused, status: 403},
		{name: "query", query: "?private-query=payload", status: 404},
		{name: "media type", media: "text/plain", status: 415},
		{name: "other catalog model", otherModel: true, status: 404},
		{name: "store true", store: true, status: 400, param: "store"},
		{name: "previous response", fields: `,"previous_response_id":"private-response-sentinel"`, status: 400},
		{name: "unknown field", fields: `,"private-unknown-field":{"api_key":"private-key-sentinel"}`, status: 400},
		{name: "request credentials", fields: `,"providerOptions":{"gateway":{"byok":{"anthropic":[{"apiKey":"private-key-sentinel"}]}}}`, status: 400},
		{name: "hosted tool", fields: `,"tools":[{"type":"file_search"}]`, status: 400},
		{name: "invalid output token limit", fields: `,"max_output_tokens":0`, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selected := model
			if tc.otherModel {
				selected = otherModel
			}
			body := fmt.Sprintf(`{"model":%q,"store":%t,"input":"private-request-sentinel"%s}`, selected, tc.store, tc.fields)
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+tc.query, strings.NewReader(body))
			require.NoError(t, err)
			media := tc.media
			if media == "" {
				media = "application/json"
			}
			r.Header.Set("Content-Type", media)
			if tc.auth != nil {
				tc.auth(r)
			} else {
				accepted(r)
			}
			status, body := do(t, r)
			assert.Equal(t, tc.status, status)
			assertResponsesError(t, tc.status, tc.param, body)
			checkNoAttempts(t)
		})
	}
	accessDecisions := func() []string {
		var decisions []string
		for line := range strings.Lines(h.metrics(t)) {
			if strings.HasPrefix(line, "grafana_ai_gateway_access_decisions_total{") {
				decisions = append(decisions, line)
			}
		}
		return decisions
	}
	decisions := accessDecisions()
	require.NotEmpty(t, decisions, "successful and refused requests must record decisions")
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			r, err := http.NewRequestWithContext(t.Context(), method, url, nil)
			require.NoError(t, err)
			accepted(r)
			response, err := http.DefaultClient.Do(r)
			require.NoError(t, err)
			defer func() { _ = response.Body.Close() }()
			assert.Equal(t, http.StatusMethodNotAllowed, response.StatusCode)
			assert.Equal(t, http.MethodPost, response.Header.Get("Allow"))
			assert.NotContains(t, response.Header.Get("Content-Type"), "application/json")
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			if method == http.MethodHead {
				assert.Empty(t, body)
			} else {
				assert.Equal(t, "Method Not Allowed\n", string(body))
			}
			assert.Equal(t, decisions, accessDecisions(), "wrong method must not invoke access policy")
			checkNoAttempts(t)
		})
	}
}

func assertResponsesError(t *testing.T, status int, param, body string) {
	t.Helper()
	want := map[int][3]string{
		400: {"invalid or unsupported request", "invalid_request_error", "invalid_request"},
		403: {"permission denied", "permission_error", "permission_denied"},
		404: {"model or route not found", "invalid_request_error", "model_not_found"},
		415: {"JSON content type required", "invalid_request_error", "unsupported_media_type"},
		424: {"upstream dependency failed", "server_error", "failed_dependency"},
		500: {"internal error", "server_error", "internal_error"},
	}
	doc, ok := want[status]
	require.True(t, ok, "unexpected status %d", status)
	field := "null"
	if param != "" {
		field = fmt.Sprintf("%q", param)
	}
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"message":%q,"type":%q,"param":%s,"code":%q}}`, doc[0], doc[1], field, doc[2]), body)
}

func TestResponses_StreamIsIncrementalAndCancelReachesProvider(t *testing.T) {
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, shippedOptions())
	release := h.anthropic.hold()
	defer close(release)
	token := h.host.AddServiceAccount("responses-stream", testNamespace)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url("v1/responses"), strings.NewReader(`{"model":"public","input":"hi","store":false,"stream":true,"max_output_tokens":16}`))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")
	bearer(token)(request)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode)

	var seen strings.Builder
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() {
		seen.WriteString(scanner.Text() + "\n")
		if strings.Contains(seen.String(), `"delta":"first"`) {
			break
		}
	}
	require.Contains(t, seen.String(), `"delta":"first"`, "first delta must arrive while the provider is still held")
	assert.NotContains(t, seen.String(), "response.completed")

	cancel()
	select {
	case <-h.anthropic.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("provider request was not canceled after the caller canceled")
	}
}

func TestResponses_ToolCallAndContinuation(t *testing.T) {
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, shippedOptions())
	h.anthropic.toolUse.Store(true)
	token := h.host.AddServiceAccount("responses-tools", testNamespace)
	client := openai.NewClient(option.WithBaseURL(h.url("v1/")), option.WithAPIKey(token), option.WithMaxRetries(0))
	tools := []responses.ToolUnionParam{responses.ToolParamOfFunction("lookup", map[string]any{
		"type":       "object",
		"properties": map[string]any{"city": map[string]any{"type": "string"}},
	}, false)}
	first := responses.ResponseNewParams{
		Model:           "public",
		Input:           responses.ResponseNewParamsInputUnion{OfString: openai.String("weather in Oslo?")},
		Tools:           tools,
		Store:           openai.Bool(false),
		MaxOutputTokens: openai.Int(64),
	}

	stream := client.Responses.NewStreaming(t.Context(), first)
	var arguments string
	var call responses.ResponseFunctionToolCall
	var events []string
	for stream.Next() {
		events = append(events, stream.Current().Type)
		switch event := stream.Current().AsAny().(type) {
		case responses.ResponseFunctionCallArgumentsDeltaEvent:
			arguments += event.Delta
		case responses.ResponseCompletedEvent:
			for _, item := range event.Response.Output {
				if item.Type == "function_call" {
					call = item.AsFunctionCall()
				}
			}
		}
	}
	require.NoError(t, stream.Err())
	assertResponsesCompleted(t, events)
	assert.JSONEq(t, `{"city":"Oslo"}`, arguments)
	assert.Equal(t, "lookup", call.Name)
	assert.JSONEq(t, `{"city":"Oslo"}`, call.Arguments)
	require.Equal(t, "toolu_1", call.CallID)

	callOutput := responses.ResponseInputItemParamOfFunctionCallOutput("sunny, 21C")
	callOutput.OfFunctionCallOutput.CallID = openai.String(call.CallID)
	second := responses.ResponseNewParams{
		Model: "public",
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage("weather in Oslo?", responses.EasyInputMessageRoleUser),
			responses.ResponseInputItemParamOfFunctionCall(call.Arguments, call.CallID, call.Name),
			callOutput,
		}},
		Tools:           tools,
		Store:           openai.Bool(false),
		MaxOutputTokens: openai.Int(64),
	}
	var text string
	var completed *responses.Response
	continued := client.Responses.NewStreaming(t.Context(), second)
	events = events[:0]
	for continued.Next() {
		events = append(events, continued.Current().Type)
		switch event := continued.Current().AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			text += event.Delta
		case responses.ResponseCompletedEvent:
			completed = &event.Response
		}
	}
	require.NoError(t, continued.Err())
	assertResponsesCompleted(t, events)
	require.NotNil(t, completed)
	assert.Equal(t, "firstsecond", text)
	assert.Equal(t, text, completed.OutputText())

	keys, bodies := h.anthropic.nativeCalls()
	assert.Equal(t, []string{providerSecret, providerSecret}, keys, "one generation per turn, using only the configured provider key")
	require.Len(t, bodies, 2)
	assert.NotContains(t, bodies[0], `"type":"tool_result"`)
	var followup struct {
		Messages []struct {
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(bodies[1]), &followup))
	require.Len(t, followup.Messages, 3)
	assert.Equal(t, "assistant", followup.Messages[1].Role)
	assert.Equal(t, "user", followup.Messages[2].Role)
	require.Len(t, followup.Messages[1].Content, 1)
	require.Len(t, followup.Messages[2].Content, 1)
	assert.JSONEq(t, fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"lookup","input":{"city":"Oslo"}}`, call.CallID), string(followup.Messages[1].Content[0]))
	assert.JSONEq(t, fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":[{"type":"text","text":"sunny, 21C"}]}`, call.CallID), string(followup.Messages[2].Content[0]))
}

func assertResponsesCompleted(t *testing.T, events []string) {
	t.Helper()
	require.NotEmpty(t, events)
	assert.Equal(t, "response.completed", events[len(events)-1])
	for _, event := range events[:len(events)-1] {
		assert.NotContains(t, []string{"response.completed", "response.failed", "response.incomplete"}, event)
	}
}

func TestResponses_RouteDeadlineEndsTheModelCall(t *testing.T) {
	const routeDeadline = 300 * time.Millisecond
	post := func(h *harness, body string) (*http.Response, error) {
		token := h.host.AddServiceAccount("responses-deadline", testNamespace)
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url("v1/responses"), strings.NewReader(body))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/json")
		bearer(token)(request)
		return http.DefaultClient.Do(request)
	}

	for _, stream := range []string{"false", "true"} {
		t.Run("before output/stream="+stream, func(t *testing.T) {
			h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{routeDeadline: routeDeadline})
			h.anthropic.block.Store(true)
			start := time.Now()
			response, err := post(h, `{"model":"public","input":"hi","store":false,"stream":`+stream+`,"max_output_tokens":16}`)
			if err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				assert.NotEqual(t, http.StatusOK, response.StatusCode)
			}
			select {
			case err := <-h.anthropic.blocked:
				require.Error(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("route deadline did not cancel the provider request")
			}
			assert.GreaterOrEqual(t, time.Since(start), routeDeadline)
			assert.Less(t, time.Since(start), 5*time.Second)
		})
	}

	t.Run("mid stream", func(t *testing.T) {
		h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{routeDeadline: routeDeadline})
		release := h.anthropic.hold()
		defer close(release)
		response, err := post(h, `{"model":"public","input":"hi","store":false,"stream":true,"max_output_tokens":16}`)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()
		body, _ := io.ReadAll(response.Body)
		select {
		case <-h.anthropic.canceled:
		case <-time.After(5 * time.Second):
			t.Fatal("route deadline did not cancel the provider request")
		}
		assert.Contains(t, string(body), `"delta":"first"`)
		assert.NotContains(t, string(body), "response.completed")
	})
}
