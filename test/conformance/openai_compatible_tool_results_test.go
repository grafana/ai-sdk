//go:build conformance

package conformance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type multipartToolResultTransport func(*http.Request) (*http.Response, error)

func (f multipartToolResultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOpenAICompatibleToolResults(t *testing.T) {
	dir := "testdata/openai-compatible-tool-results"
	data, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	require.NoError(t, err)
	var fixtures struct {
		ScalarOutputs []provider.ToolResultOutput
		Cases         []struct {
			Name          string
			Modes         []string
			Parts         []provider.ToolResultContentValue
			GoError       string
			ResultOptions provider.ProviderOptions
		}
	}
	require.NoError(t, json.Unmarshal(data, &fixtures))
	require.NotEmpty(t, fixtures.Cases)
	expected, err := readJSONL[struct {
		Name   string
		Mode   string
		Unary  *json.RawMessage
		Stream *json.RawMessage
	}](filepath.Join(dir, "expected-requests.jsonl"))
	require.NoError(t, err)

	i := 0
	for _, tc := range fixtures.Cases {
		multipart := provider.ToolResultPart("multi", "lookup", &provider.ToolResultOutput{
			Type: provider.ToolOutputContent, Content: tc.Parts,
		})
		multipart.ProviderOptions = tc.ResultOptions
		if multipart.ProviderOptions == nil {
			multipart.ProviderOptions = provider.BuildProviderOptions(provider.RawProviderOption{
				Key: "openaiCompatible", Raw: json.RawMessage(`{"tag":"result"}`),
			})
		}
		results := []provider.ContentPart{multipart}
		for j := range fixtures.ScalarOutputs {
			results = append(results, provider.ToolResultPart(fmt.Sprintf("scalar-%d", j), "lookup", &fixtures.ScalarOutputs[j]))
		}
		for _, mode := range tc.Modes {
			require.Less(t, i, len(expected))
			want := expected[i]
			i++
			require.Equal(t, tc.Name, want.Name)
			require.Equal(t, mode, want.Mode)

			t.Run(tc.Name+"/"+mode, func(t *testing.T) {
				opts := provider.CallOptions{
					Prompt: []provider.Message{provider.NewToolMessage(results...)},
					ProviderOptions: provider.BuildProviderOptions(provider.RawProviderOption{
						Key: "custom-provider", Raw: json.RawMessage(`{
							"messages": [], "tools": [], "tool_choice": "required",
							"stream": false, "stream_options": {"include_usage": false}
						}`),
					}),
				}
				for _, streaming := range []bool{false, true} {
					name, body := "unary", want.Unary
					if streaming {
						name, body = "stream", want.Stream
					}
					t.Run(name, func(t *testing.T) {
						var wantError string
						if mode == "enabled" {
							wantError = tc.GoError
						}
						require.Equal(t, wantError != "", body == nil)
						checkMultipartToolResultRequest(t, opts, mode, streaming, body, wantError)
					})
				}
			})
		}
	}
	require.Len(t, expected, i)
}

func checkMultipartToolResultRequest(t *testing.T, opts provider.CallOptions, mode string, streaming bool, want *json.RawMessage, wantError string) {
	t.Helper()
	var requestBody []byte
	requests := 0
	captured := errors.New("request captured")
	client := &http.Client{Transport: multipartToolResultTransport(func(req *http.Request) (*http.Response, error) {
		defer func() { _ = req.Body.Close() }()
		requests++
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "https://example.com/v1/chat/completions", req.URL.String())
		var err error
		requestBody, err = io.ReadAll(req.Body)
		require.NoError(t, err)
		return nil, captured
	})}
	modelOpts := []openaicompatible.Option{
		openaicompatible.WithBaseURL("https://example.com/v1"),
		openaicompatible.WithProviderName("custom-provider.chat"),
		openaicompatible.WithIncludeUsage(true),
		openaicompatible.WithHTTPClient(client),
	}
	switch mode {
	case "default":
	case "disabled", "enabled":
		modelOpts = append(modelOpts, openaicompatible.WithMultipartToolContent(mode == "enabled"))
	default:
		require.FailNowf(t, "unknown multipart mode", "%q", mode)
	}
	model := openaicompatible.New("test-model", modelOpts...)
	var err error
	if streaming {
		_, err = model.DoStream(t.Context(), opts)
	} else {
		_, err = model.DoGenerate(t.Context(), opts)
	}
	if wantError != "" {
		require.ErrorContains(t, err, wantError)
		assert.Zero(t, requests, "conversion must fail before transport")
		return
	}
	require.ErrorIs(t, err, captured)
	assert.Equal(t, 1, requests)
	assert.JSONEq(t, string(*want), string(requestBody))
}
