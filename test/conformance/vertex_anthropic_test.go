//go:build conformance

package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/stretchr/testify/require"
)

type vertexAnthropicInput struct {
	Project  string               `json:"project"`
	Location string               `json:"location"`
	Model    string               `json:"model"`
	Options  provider.CallOptions `json:"options"`
	Stream   bool                 `json:"stream"`
	Response []byte               `json:"response"`
}

type vertexAnthropicRequest struct {
	Method        string          `json:"method"`
	Origin        string          `json:"origin"`
	Path          string          `json:"path"`
	Query         string          `json:"query"`
	Auth          string          `json:"auth"`
	APIKey        bool            `json:"apiKey"`
	VersionHeader bool            `json:"versionHeader"`
	Beta          string          `json:"beta"`
	ContentType   string          `json:"contentType"`
	Body          json.RawMessage `json:"body"`
}

type vertexAnthropicReplay struct {
	Request vertexAnthropicRequest `json:"request"`
	Output  json.RawMessage        `json:"output"`
}

type vertexAnthropicTransport func(*http.Request) (*http.Response, error)

func (f vertexAnthropicTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const (
	vertexFixtureTokenURL = "https://vertex-oauth.invalid/token"
	vertexFixtureGoToken  = "offline-vertex-go-token"
)

const vertexAnthropicBody = `{
  "anthropic_version":"vertex-2023-10-16",
  "max_tokens":512,
  "system":[{"type":"text","text":"Give a concise forecast."}],
  "messages":[{"role":"user","content":[{"type":"text","text":"What is the weather?"}]}],
  "tools":[{
    "name":"json","description":"Return the forecast.",
    "input_schema":{"type":"object","properties":{"elements":{"type":"array"}},"required":["elements"],"additionalProperties":false}%s
  }]%s
}`

func TestVertexAnthropicDifferential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "adc.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"type":"authorized_user","client_id":"fixture-client","client_secret":"fixture-secret","refresh_token":"fixture-refresh","token_uri":"`+vertexFixtureTokenURL+`"}`), 0o600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "")
	t.Setenv("GOOGLE_API_USE_CLIENT_CERTIFICATE", "false")
	t.Setenv("GOOGLE_API_USE_MTLS_ENDPOINT", "never")
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network disabled in Vertex conformance")
	}}

	for _, tc := range []struct {
		name     string
		fixture  string
		stream   bool
		controls bool
	}{
		{name: "unary", fixture: "anthropic/upstream/unary-json-tool/input.response.json"},
		{name: "stream", fixture: "anthropic/upstream/json-tool-1/input.chunks.txt", stream: true},
		{name: "unary controls", fixture: "anthropic/upstream/unary-json-tool/input.response.json", controls: true},
		{name: "stream controls", fixture: "anthropic/upstream/json-tool-1/input.chunks.txt", stream: true, controls: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, err := os.ReadFile(tc.fixture)
			require.NoError(t, err)
			maxTokens := 512
			input := vertexAnthropicInput{
				Project: "offline vertex", Location: "us-east5", Model: "claude-haiku-4-5@20251001",
				Options: provider.CallOptions{
					Prompt:          []provider.Message{provider.NewSystemMessage("Give a concise forecast."), provider.UserText("What is the weather?")},
					MaxOutputTokens: &maxTokens,
					Tools:           []provider.Tool{{Type: provider.ToolTypeFunction, Name: "json", Description: "Return the forecast.", InputSchema: json.RawMessage(`{"type":"object","properties":{"elements":{"type":"array"}},"required":["elements"],"additionalProperties":false}`)}},
				},
				Stream: tc.stream, Response: vertexAnthropicResponse(t, fixture, tc.stream),
			}
			want := expectedVertexAnthropicRequest(tc.stream)
			if tc.controls {
				input.Options.ProviderOptions = provider.BuildProviderOptions(provider.RawProviderOption{
					Key: "anthropic",
					Raw: json.RawMessage(`{
						"cacheControl":{"type":"ephemeral"},
						"metadata":{"userId":"opaque"},
						"speed":"fast",
						"serviceTier":"priority",
						"inferenceGeo":"us",
						"thinking":{"type":"adaptive","display":"updates","blockBinding":{"prefixMismatchBehavior":"drop_block"}}
					}`),
				})
				var expected map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(want.Body, &expected))
				expected["cache_control"] = json.RawMessage(`{"type":"ephemeral"}`)
				expected["metadata"] = json.RawMessage(`{"user_id":"opaque"}`)
				expected["speed"] = json.RawMessage(`"fast"`)
				expected["service_tier"] = json.RawMessage(`"priority"`)
				expected["inference_geo"] = json.RawMessage(`"us"`)
				expected["thinking"] = json.RawMessage(`{"type":"adaptive","display":"updates","block_binding":{"prefix_mismatch_behavior":"drop_block"}}`)
				want.Body, err = json.Marshal(expected)
				require.NoError(t, err)
				want.Beta = "fast-mode-2026-02-01,thinking-binding-controls-2026-08-01,thinking-display-updates-2026-08-18"
			}
			ts := runTSVertexAnthropic(t, input)
			goReplay := runGoVertexAnthropic(t, input, nil)
			require.NoError(t, compareVertexRequest(want, ts.Request), "TypeScript")
			require.NoError(t, compareVertexRequest(want, goReplay.Request), "Go")
			if !tc.stream {
				upstream := normalizeVertexUnary(t, ts.Output)
				assertVertexUsage(t, upstream, 1151, 87)
				require.Equal(t, upstream, normalizeVertexUnary(t, goReplay.Output))
				return
			}
			var parts providerPartsCall
			require.NoError(t, json.Unmarshal(ts.Output, &parts))
			require.Len(t, parts, 9)
			require.Equal(t, string(provider.PartToolInputDelta), parts[4]["type"])
			require.Equal(t, string(provider.PartToolInputDelta), parts[5]["type"])
			assertVertexUsage(t, parts[8], 849, 47)
			require.NoError(t, compareVertexStream(t, ts.Output, goReplay.Output))
			if !tc.controls {
				checkVertexAnthropicNegativeControls(t, input, fixture, want, ts.Output)
			}
		})
	}
}

func vertexAnthropicResponse(t *testing.T, fixture []byte, stream bool) []byte {
	t.Helper()
	if !stream {
		return fixture
	}
	w := httptest.NewRecorder()
	writeFixtureForTest(t, SSEFraming{}, w, fixture)
	return w.Body.Bytes()
}

func runTSVertexAnthropic(t *testing.T, input vertexAnthropicInput) vertexAnthropicReplay {
	t.Helper()
	data, err := json.Marshal(input)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--import", "tsx", "vertex-anthropic.mts")
	cmd.Dir = "tools"
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, "TS Vertex witness: %s", &stderr)
	var result vertexAnthropicReplay
	require.NoError(t, json.Unmarshal(out, &result))
	return result
}

func runGoVertexAnthropic(t *testing.T, input vertexAnthropicInput, alterTarget func(*http.Request)) vertexAnthropicReplay {
	t.Helper()
	var requests []vertexAnthropicRequest
	var tokenCalls int
	client := &http.Client{Transport: vertexAnthropicTransport(func(r *http.Request) (*http.Response, error) {
		if r.Body == nil {
			return nil, errors.New("missing request body")
		}
		defer func() { _ = r.Body.Close() }()
		if r.URL.String() == vertexFixtureTokenURL {
			tokenCalls++
			return vertexFixtureHTTPResponse("application/json", []byte(`{"access_token":"`+vertexFixtureGoToken+`","token_type":"Bearer","expires_in":3600}`)), nil
		}
		if alterTarget != nil {
			r = r.Clone(r.Context())
			alterTarget(r)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		auth := "unexpected"
		switch r.Header.Get("Authorization") {
		case "Bearer " + vertexFixtureGoToken:
			auth = "bearer"
		case "":
			auth = "absent"
		}
		query := r.URL.RawQuery
		if query != "" || r.URL.ForceQuery {
			query = "?" + query
		}
		requests = append(requests, vertexAnthropicRequest{
			Method: r.Method, Origin: r.URL.Scheme + "://" + r.URL.Host, Path: r.URL.EscapedPath(), Query: query,
			Auth: auth, APIKey: len(r.Header.Values("x-api-key"))+len(r.Header.Values("x-goog-api-key")) > 0, VersionHeader: len(r.Header.Values("anthropic-version")) > 0,
			Beta: strings.Join(r.Header.Values("anthropic-beta"), ","), ContentType: r.Header.Get("content-type"), Body: body,
		})
		contentType := "application/json"
		if input.Stream {
			contentType = "text/event-stream"
		}
		return vertexFixtureHTTPResponse(contentType, input.Response), nil
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	model, err := anthropic.NewVertex(ctx, input.Location, input.Project, input.Model,
		anthropic.WithHTTPClient(client), anthropic.WithRequestOptions(option.WithMaxRetries(0)))
	require.NoError(t, err)
	var output any
	if input.Stream {
		result, err := model.DoStream(ctx, input.Options)
		require.NoError(t, err)
		parts := []provider.StreamPart{}
		for part := range result.Stream {
			parts = append(parts, part)
		}
		output = parts
	} else {
		result, err := model.DoGenerate(ctx, input.Options)
		require.NoError(t, err)
		warnings := result.Warnings
		if warnings == nil {
			warnings = []provider.Warning{}
		}
		output = map[string]any{"content": result.Content, "finishReason": result.FinishReason, "usage": result.Usage, "warnings": warnings}
	}
	require.Equal(t, 1, tokenCalls, "Vertex must use the fixture ADC token exchange")
	require.Len(t, requests, 1, "Vertex must make exactly one inference request")
	data, err := json.Marshal(output)
	require.NoError(t, err)
	return vertexAnthropicReplay{Request: requests[0], Output: data}
}

func vertexFixtureHTTPResponse(contentType string, body []byte) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

func expectedVertexAnthropicRequest(stream bool) vertexAnthropicRequest {
	action, toolSuffix, bodySuffix := "rawPredict", "", ""
	if stream {
		action, toolSuffix, bodySuffix = "streamRawPredict", `,"eager_input_streaming":true`, `,"stream":true`
	}
	return vertexAnthropicRequest{
		Method:      http.MethodPost,
		Origin:      "https://us-east5-aiplatform.googleapis.com",
		Path:        "/v1/projects/offline%20vertex/locations/us-east5/publishers/anthropic/models/claude-haiku-4-5@20251001:" + action,
		Auth:        "bearer",
		ContentType: "application/json",
		Body:        json.RawMessage(fmt.Sprintf(vertexAnthropicBody, toolSuffix, bodySuffix)),
	}
}

func compareVertexRequest(want, got vertexAnthropicRequest) error {
	for _, field := range []struct{ name, want, got string }{
		{"method", want.Method, got.Method}, {"origin", want.Origin, got.Origin},
		{"path", want.Path, got.Path}, {"query", want.Query, got.Query}, {"auth", want.Auth, got.Auth},
		{"content-type", want.ContentType, got.ContentType},
		{"anthropic-beta", want.Beta, normalizeBetaHeader(got.Beta)},
	} {
		if field.want != field.got {
			return fmt.Errorf("vertex request %s: want %q, got %q", field.name, field.want, field.got)
		}
	}
	if want.VersionHeader != got.VersionHeader {
		return fmt.Errorf("vertex request anthropic-version header present: want %t, got %t", want.VersionHeader, got.VersionHeader)
	}
	if want.APIKey != got.APIKey {
		return fmt.Errorf("vertex request API-key header present: want %t, got %t", want.APIKey, got.APIKey)
	}
	var expected, actual any
	if err := json.Unmarshal(want.Body, &expected); err != nil {
		return fmt.Errorf("vertex request expected JSON: %w", err)
	}
	if err := json.Unmarshal(got.Body, &actual); err != nil {
		return fmt.Errorf("vertex request actual JSON: %w", err)
	}
	if !reflect.DeepEqual(expected, actual) {
		return fmt.Errorf("vertex request body:\n  want %s\n  got  %s", mustJSON(expected), mustJSON(actual))
	}
	return nil
}

func normalizeVertexUnary(t *testing.T, output json.RawMessage) map[string]any {
	t.Helper()
	var result map[string]any
	require.NoError(t, json.Unmarshal(output, &result))
	content, ok := result["content"].([]any)
	require.True(t, ok)
	require.Len(t, content, 1)
	part, ok := content[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, string(provider.ContentToolCall), part["type"])
	require.Equal(t, "json", part["toolName"])
	input, ok := part["input"].(string)
	require.True(t, ok)
	var args map[string]any
	require.NoError(t, json.Unmarshal([]byte(input), &args))
	require.Contains(t, args, "elements")
	part["input"] = args
	return result
}

func assertVertexUsage(t *testing.T, result map[string]any, input, output int) {
	t.Helper()
	require.JSONEq(t, `{"unified":"tool-calls","raw":"tool_use"}`, mustJSON(result["finishReason"]))
	var usage provider.Usage
	require.NoError(t, json.Unmarshal([]byte(mustJSON(result["usage"])), &usage))
	require.Equal(t, &input, usage.InputTokens.Total)
	require.Equal(t, &output, usage.OutputTokens.Total)
}

func compareVertexStream(t *testing.T, ts, goOutput json.RawMessage) error {
	t.Helper()
	var upstream, actual providerPartsCall
	require.NoError(t, json.Unmarshal(ts, &upstream))
	require.NoError(t, json.Unmarshal(goOutput, &actual))
	if len(upstream) == 0 || len(actual) == 0 || upstream[len(upstream)-1]["type"] != string(provider.PartFinish) || actual[len(actual)-1]["type"] != string(provider.PartFinish) {
		return errors.New("vertex stream must end with finish")
	}
	upstreamUsage := upstream[len(upstream)-1]["usage"]
	if usage := actual[len(actual)-1]["usage"]; !reflect.DeepEqual(upstreamUsage, usage) {
		return fmt.Errorf("vertex stream finish usage: want %s, got %s", mustJSON(upstreamUsage), mustJSON(usage))
	}

	var startMetadata map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{
	  "provider":"anthropic.vertex","responseHeaders":{"Content-Type":"text/event-stream"},
	  "usage":{"inputTokens":{"total":849,"noCache":849,"cacheRead":0,"cacheWrite":0},"outputTokens":{"total":0},
	    "raw":{"service_tier":"standard","input_tokens":849,"output_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,
	      "cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}
	}`), &startMetadata))
	for _, part := range upstream {
		if part["type"] != string(provider.PartResponseMeta) {
			continue
		}
		for key, value := range startMetadata {
			if _, exists := part[key]; exists {
				return fmt.Errorf("vertex stream: unexpected TypeScript response-metadata field %s", key)
			}
			part[key] = value
		}
	}
	if mismatch := providerPartsMismatch([]providerPartsCall{upstream}, []providerPartsCall{actual}); mismatch != "" {
		return fmt.Errorf("vertex stream ordered parts: %s", mismatch)
	}
	return nil
}

func checkVertexAnthropicNegativeControls(t *testing.T, input vertexAnthropicInput, fixture []byte, want vertexAnthropicRequest, tsOutput json.RawMessage) {
	t.Helper()
	for _, tc := range []struct {
		name, mismatch string
		alterTarget    func(*http.Request)
	}{
		{"direct-endpoint", "vertex request origin", func(r *http.Request) {
			r.URL.Host, r.URL.Path, r.URL.RawPath = "api.anthropic.com", "/v1/messages", ""
		}},
		{"unary-action", "vertex request path", func(r *http.Request) {
			r.URL.Path = strings.Replace(r.URL.Path, ":streamRawPredict", ":rawPredict", 1)
			r.URL.RawPath = strings.Replace(r.URL.RawPath, ":streamRawPredict", ":rawPredict", 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runGoVertexAnthropic(t, input, tc.alterTarget)
			err := compareVertexRequest(want, got.Request)
			require.ErrorContains(t, err, tc.mismatch)
			t.Log(err)
		})
	}
	t.Run("lost-delta", func(t *testing.T) {
		line := []byte("{\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"}\"}}\n")
		require.Equal(t, 1, bytes.Count(fixture, line))
		input.Response = vertexAnthropicResponse(t, bytes.Replace(fixture, line, nil, 1), true)
		got := runGoVertexAnthropic(t, input, nil)
		err := compareVertexStream(t, tsOutput, got.Output)
		require.ErrorContains(t, err, "vertex stream ordered parts")
		require.ErrorContains(t, err, "tool-input-delta")
		t.Log(err)
	})
	t.Run("lost-final-usage", func(t *testing.T) {
		lines := bytes.Split(fixture, []byte("\n"))
		changed := 0
		for i, line := range lines {
			if extractSSEEventType(string(line)) != "message_delta" {
				continue
			}
			var event map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(line, &event))
			require.Contains(t, event, "usage")
			delete(event, "usage")
			data, err := json.Marshal(event)
			require.NoError(t, err)
			lines[i] = data
			changed++
		}
		require.Equal(t, 1, changed)
		input.Response = vertexAnthropicResponse(t, bytes.Join(lines, []byte("\n")), true)
		got := runGoVertexAnthropic(t, input, nil)
		err := compareVertexStream(t, tsOutput, got.Output)
		require.ErrorContains(t, err, "vertex stream finish usage")
		t.Log(err)
	})
}
