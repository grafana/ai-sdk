package mantle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/ai-sdk/provider"
	openaiprovider "github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewResponses_GenerateAndContinue(t *testing.T) {
	var requests []*http.Request
	var bodies [][]byte
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Clone(req.Context()))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		bodies = append(bodies, body)
		return jsonHTTPResponse(req, http.StatusOK, responseWithMessage), nil
	})}

	model, err := NewResponses(
		t.Context(),
		"openai.gpt-5.6-luna",
		Config{
			BaseURL:  "https://provider.example.test/openai/v1",
			SkipAuth: true,
		},
		option.WithHTTPClient(client),
		option.WithMaxRetries(0),
		option.WithHeader("X-Configured", "configured"),
	)
	require.NoError(t, err)
	assert.Equal(t, "v4", model.SpecificationVersion())
	assert.Equal(t, "bedrock-mantle.responses", model.Provider())
	assert.Equal(t, "openai.gpt-5.6-luna", model.ModelID())

	first, err := model.DoGenerate(t.Context(), provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hi")},
		ProviderOptions: provider.BuildProviderOptions(openaiprovider.OpenAIResponsesOptions{
			Instructions: "be concise",
		}),
		Headers: map[string]string{"X-Call": "call"},
	})
	require.NoError(t, err)
	require.Len(t, first.Content, 1)
	require.NotNil(t, first.Response)
	assert.Equal(t, "bedrock-mantle.responses", first.Response.Provider)
	require.Contains(t, first.ProviderMetadata, "openai")
	assert.NotContains(t, first.ProviderMetadata, "bedrock-mantle.responses")
	assert.JSONEq(t, `{"responseId":"resp_123","inputTransformations":[]}`, string(first.ProviderMetadata["openai"]))
	require.Contains(t, first.Content[0].ProviderMetadata, "openai")

	partOptions := make(provider.ProviderOptions, len(first.Content[0].ProviderMetadata))
	for name, raw := range first.Content[0].ProviderMetadata {
		partOptions[name] = provider.RawProviderOption{Key: name, Raw: raw}
	}
	_, err = model.DoGenerate(t.Context(), provider.CallOptions{
		Prompt: []provider.Message{
			provider.UserText("hi"),
			provider.NewAssistantMessage(provider.ContentPart{
				Type:            provider.ContentPartTypeText,
				Text:            first.Content[0].Text,
				ProviderOptions: partOptions,
			}),
			provider.UserText("continue"),
		},
	})
	require.NoError(t, err)
	require.Len(t, requests, 2)
	require.Len(t, bodies, 2)

	assert.Equal(t, http.MethodPost, requests[0].Method)
	assert.Equal(t, "https://provider.example.test/openai/v1/responses", requests[0].URL.String())
	assert.Empty(t, requests[0].Header.Get("Authorization"))
	assert.Equal(t, "configured", requests[0].Header.Get("X-Configured"))
	assert.Equal(t, "call", requests[0].Header.Get("X-Call"))
	assert.Contains(t, string(bodies[0]), `"model":"openai.gpt-5.6-luna"`)
	assert.Contains(t, string(bodies[0]), `"instructions":"be concise"`)

	var continuation map[string]any
	require.NoError(t, json.Unmarshal(bodies[1], &continuation))
	assert.Nil(t, findInput(continuation, "item_reference"))
	assert.Contains(t, string(bodies[1]), "first answer")
}

func TestNewResponses_WebSearchSourcesInclude(t *testing.T) {
	yes, no := true, false
	const sources = "web_search_call.action.sources"
	for _, tc := range []struct {
		name     string
		stream   bool
		perCall  *bool
		explicit bool
	}{
		{name: "generate default"},
		{name: "stream default", stream: true},
		{name: "generate per-call true", perCall: &yes},
		{name: "stream per-call true", stream: true, perCall: &yes},
		{name: "generate per-call false", perCall: &no},
		{name: "stream per-call false", stream: true, perCall: &no},
		{name: "generate explicit include retained", explicit: true},
		{name: "stream explicit include retained", stream: true, explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				var body map[string]any
				require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
				tools, ok := body["tools"].([]any)
				require.True(t, ok)
				require.Len(t, tools, 2)
				assert.Equal(t, "web_search", tools[0].(map[string]any)["type"])
				assert.Equal(t, "code_interpreter", tools[1].(map[string]any)["type"])
				include, ok := body["include"].([]any)
				require.True(t, ok)
				assert.Contains(t, include, "reasoning.encrypted_content")
				assert.Contains(t, include, "code_interpreter_call.outputs")
				assert.Contains(t, include, "message.output_text.logprobs")
				assert.EqualValues(t, 3, body["top_logprobs"])
				if tc.explicit {
					assert.Contains(t, include, sources)
					return jsonHTTPResponse(req, http.StatusBadRequest, `{"error":{"message":"unsupported include","type":"invalid_request_error"}}`), nil
				}
				if assert.NotContains(t, include, sources) {
					if tc.stream {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
							Body: io.NopCloser(strings.NewReader("event: response.created\n" +
								`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-5.6-luna","object":"response","status":"in_progress","output":[]}}` + "\n\n" +
								"event: response.completed\n" +
								`data: {"type":"response.completed","sequence_number":1,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-5.6-luna","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}` + "\n\n")),
							Request: req,
						}, nil
					}
					return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
				}
				return jsonHTTPResponse(req, http.StatusBadRequest, `{"error":{"message":"unsupported include","type":"invalid_request_error"}}`), nil
			})}
			model, err := NewResponses(t.Context(), "openai.gpt-5.6-luna",
				Config{BaseURL: "https://provider.example.test/openai/v1", SkipAuth: true},
				option.WithHTTPClient(client), option.WithMaxRetries(0))
			require.NoError(t, err)
			logprobs := int64(3)
			popts := openaiprovider.OpenAIResponsesOptions{
				Store: &no, ForceReasoning: &yes, Logprobs: &openaiprovider.LogprobsOption{Int: &logprobs},
				IncludeWebSearchSources: tc.perCall,
			}
			if tc.explicit {
				popts.Include = []string{sources}
			}
			call := provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hi")},
				Tools: []provider.Tool{
					{Type: provider.ToolTypeProvider, ID: "openai.web_search", Name: "search"},
					{Type: provider.ToolTypeProvider, ID: "openai.code_interpreter", Name: "python"},
				},
				ProviderOptions: provider.BuildProviderOptions(popts),
			}
			if tc.stream {
				result, err := model.DoStream(t.Context(), call)
				if tc.explicit {
					require.ErrorContains(t, err, "unsupported include")
					return
				}
				require.NoError(t, err)
				var finished, attributed bool
				for part := range result.Stream {
					assert.NotEqual(t, provider.PartError, part.Type)
					if part.Type == provider.PartResponseMeta {
						attributed = true
						assert.Equal(t, "bedrock-mantle.responses", part.Provider)
					}
					if part.Type == provider.PartFinish {
						finished = true
					}
				}
				assert.True(t, attributed)
				assert.True(t, finished)
			} else {
				result, err := model.DoGenerate(t.Context(), call)
				if tc.explicit {
					require.ErrorContains(t, err, "unsupported include")
					return
				}
				require.NoError(t, err)
				require.NotNil(t, result.Response)
				assert.Equal(t, "bedrock-mantle.responses", result.Response.Provider)
			}
		})
	}
}

func TestNewResponses_AssistantHistory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store bool
		text  string
		part  openaiprovider.OpenAIPartOptions
		want  map[string]any
	}{
		{name: "unstored without ID", text: "The code word is cobalt.", want: map[string]any{"role": "assistant", "content": "The code word is cobalt."}},
		{name: "stored without ID", store: true, text: "The code word is cobalt.", want: map[string]any{"role": "assistant", "content": "The code word is cobalt."}},
		{name: "unstored with ID", text: "The code word is cobalt.", part: openaiprovider.OpenAIPartOptions{ItemID: "msg_1"}, want: map[string]any{"role": "assistant", "content": "The code word is cobalt."}},
		{name: "commentary", text: "The code word is cobalt.", part: openaiprovider.OpenAIPartOptions{ItemID: "msg_1", Phase: "commentary"}, want: map[string]any{"role": "assistant", "content": "The code word is cobalt.", "phase": "commentary"}},
		{name: "final answer", text: "The code word is cobalt.", part: openaiprovider.OpenAIPartOptions{ItemID: "msg_1", Phase: "final_answer"}, want: map[string]any{"role": "assistant", "content": "The code word is cobalt.", "phase": "final_answer"}},
		{name: "empty text", want: map[string]any{"role": "assistant", "content": ""}},
		{name: "stored reference", store: true, text: "The code word is cobalt.", part: openaiprovider.OpenAIPartOptions{ItemID: "msg_1"}, want: map[string]any{"type": "item_reference", "id": "msg_1"}},
	} {
		for _, stream := range []bool{false, true} {
			name := "unary"
			if stream {
				name = "stream"
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				var body []byte
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					var err error
					body, err = io.ReadAll(req.Body)
					require.NoError(t, err)
					if !stream {
						return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
						Body: io.NopCloser(strings.NewReader("event: response.created\n" +
							`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-oss-20b","object":"response","status":"in_progress","output":[]}}` + "\n\n" +
							"event: response.completed\n" +
							`data: {"type":"response.completed","sequence_number":1,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-oss-20b","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}}}` + "\n\n")),
						Request: req,
					}, nil
				})}
				model, err := NewResponses(t.Context(), "openai.gpt-oss-20b",
					Config{BaseURL: "https://provider.example.test/v1", SkipAuth: true},
					option.WithHTTPClient(client), option.WithMaxRetries(0))
				require.NoError(t, err)

				opts := provider.CallOptions{
					Prompt: []provider.Message{
						provider.UserText("Remember a code word."),
						provider.NewAssistantMessage(provider.ContentPart{
							Type: provider.ContentPartTypeText, Text: tc.text,
							ProviderOptions: provider.BuildProviderOptions(tc.part),
						}),
						provider.UserText("Repeat the code word only."),
					},
					ProviderOptions: provider.BuildProviderOptions(openaiprovider.OpenAIResponsesOptions{Store: &tc.store}),
				}
				if stream {
					result, err := model.DoStream(t.Context(), opts)
					require.NoError(t, err)
					var finished bool
					for part := range result.Stream {
						assert.NotEqual(t, provider.PartError, part.Type)
						if part.Type == provider.PartFinish {
							finished = true
						}
					}
					assert.True(t, finished)
				} else {
					_, err := model.DoGenerate(t.Context(), opts)
					require.NoError(t, err)
				}

				require.NotEmpty(t, body)
				var request struct {
					Input  []map[string]any `json:"input"`
					Store  *bool            `json:"store"`
					Stream bool             `json:"stream"`
				}
				require.NoError(t, json.Unmarshal(body, &request))
				require.NotNil(t, request.Store)
				assert.Equal(t, tc.store, *request.Store)
				assert.Equal(t, stream, request.Stream)
				require.Len(t, request.Input, 3)
				assert.Equal(t, "user", request.Input[0]["role"])
				assert.Equal(t, []any{map[string]any{"type": "input_text", "text": "Remember a code word."}}, request.Input[0]["content"])
				assert.Equal(t, tc.want, request.Input[1])
				assert.Equal(t, "user", request.Input[2]["role"])
				assert.Equal(t, []any{map[string]any{"type": "input_text", "text": "Repeat the code word only."}}, request.Input[2]["content"])
			})
		}
	}
}

func TestNewResponses_ReasoningPartsSharingItemID(t *testing.T) {
	firstEncrypted, lastEncrypted := "enc_first", "enc_last"
	for _, tc := range []struct {
		name  string
		store bool
		want  []any
	}{
		{name: "stored", store: true, want: []any{map[string]any{"type": "item_reference", "id": "rs_1"}}},
		{name: "unstored", want: []any{map[string]any{
			"type": "reasoning", "id": "rs_1", "encrypted_content": lastEncrypted,
			"summary": []any{
				map[string]any{"type": "summary_text", "text": "first"},
				map[string]any{"type": "summary_text", "text": "second"},
			},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				var err error
				body, err = io.ReadAll(req.Body)
				require.NoError(t, err)
				return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
			})}
			model, err := NewResponses(t.Context(), "openai.gpt-5.6-luna",
				Config{BaseURL: "https://provider.example.test/v1", SkipAuth: true},
				option.WithHTTPClient(client), option.WithMaxRetries(0))
			require.NoError(t, err)

			reasoning := func(text string, encrypted *string) provider.ContentPart {
				part := provider.ReasoningPart(text)
				part.ProviderOptions = provider.BuildProviderOptions(openaiprovider.OpenAIPartOptions{ItemID: "rs_1", ReasoningEncryptedContent: encrypted})
				return part
			}
			_, err = model.DoGenerate(t.Context(), provider.CallOptions{
				Prompt:          []provider.Message{provider.NewAssistantMessage(reasoning("first", &firstEncrypted), reasoning("second", &lastEncrypted))},
				ProviderOptions: provider.BuildProviderOptions(openaiprovider.OpenAIResponsesOptions{Store: &tc.store}),
			})
			require.NoError(t, err)

			var request struct {
				Input []any `json:"input"`
			}
			require.NoError(t, json.Unmarshal(body, &request))
			assert.Equal(t, tc.want, request.Input)
		})
	}
}

func TestNewResponses_DefaultRoutes(t *testing.T) {
	tests := []struct {
		name      string
		modelID   string
		wantRoute string
	}{
		{name: "GPT OSS 20B", modelID: "openai.gpt-oss-20b", wantRoute: "/v1/responses"},
		{name: "GPT OSS 120B", modelID: "openai.gpt-oss-120b", wantRoute: "/v1/responses"},
		{name: "GPT-6 Astra", modelID: "openai.gpt-6-astra", wantRoute: "/openai/v1/responses"},
		{name: "GPT-6 Sol", modelID: "openai.gpt-6-sol", wantRoute: "/openai/v1/responses"},
		{name: "GPT-6 Luna", modelID: "openai.gpt-6-luna", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.4", modelID: "openai.gpt-5.4", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.5", modelID: "openai.gpt-5.5", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.6 Cyber", modelID: "openai.gpt-5.6-cyber", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.6 Luna", modelID: "openai.gpt-5.6-luna", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.6 Sol", modelID: "openai.gpt-5.6-sol", wantRoute: "/openai/v1/responses"},
		{name: "GPT-5.6 Terra", modelID: "openai.gpt-5.6-terra", wantRoute: "/openai/v1/responses"},
		{name: "Daybreak Blue GPT-5.6 Sol", modelID: "openai.gpt-daybreak-blue-5.6-sol", wantRoute: "/openai/v1/responses"},
		{name: "Grok 4.3", modelID: "xai.grok-4.3", wantRoute: "/openai/v1/responses"},
		{name: "Grok 4.6", modelID: "xai.grok-4.6", wantRoute: "/openai/v1/responses"},
		{name: "Gemma 4 26B-A4B", modelID: "google.gemma-4-26b-a4b", wantRoute: "/openai/v1/responses"},
		{name: "Gemma 4 31B", modelID: "google.gemma-4-31b", wantRoute: "/openai/v1/responses"},
		{name: "Gemma 4 E2B", modelID: "google.gemma-4-e2b", wantRoute: "/openai/v1/responses"},
	}

	testedCompatibilityModels := make(map[string]struct{})
	for _, tt := range tests {
		if tt.wantRoute == "/openai/v1/responses" {
			testedCompatibilityModels[tt.modelID] = struct{}{}
		}
		t.Run(tt.name, func(t *testing.T) {
			var request *http.Request
			var body []byte
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				request = req.Clone(req.Context())
				var err error
				body, err = io.ReadAll(req.Body)
				require.NoError(t, err)
				return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
			})}
			model, err := NewResponses(
				t.Context(),
				tt.modelID,
				Config{APIKey: "token", AWSRegion: "us-east-1"},
				option.WithHTTPClient(client),
				option.WithMaxRetries(0),
			)
			require.NoError(t, err)

			_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
			require.NoError(t, err)
			require.NotNil(t, request)
			assert.Equal(t, "bedrock-mantle.us-east-1.api.aws", request.URL.Host)
			assert.Equal(t, tt.wantRoute, request.URL.Path)
			assert.Contains(t, string(body), `"model":"`+tt.modelID+`"`)
		})
	}
	assert.Equal(t, openAICompatibilityPathModels, testedCompatibilityModels,
		"every compatibility-path model must have an explicit route test")
}

func TestNewResponses_Authentication(t *testing.T) {
	t.Run("bearer rollback", func(t *testing.T) {
		t.Setenv("OPENAI_API_KEY", "hostile-openai-key")
		t.Setenv("OPENAI_BASE_URL", "https://hostile.example.test/v1")

		var request *http.Request
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req.Clone(req.Context())
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-oss-20b",
			Config{
				APIKey:    "  rollback-token  ",
				AWSRegion: "us-east-1",
				BaseURL:   "https://provider.example.test/openai/v1",
			},
			option.WithHTTPClient(client),
			option.WithMaxRetries(0),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		require.NotNil(t, request)
		assert.Equal(t, "https://provider.example.test/openai/v1/responses", request.URL.String())
		assert.Equal(t, "Bearer rollback-token", request.Header.Get("Authorization"))
		assert.Empty(t, request.Header.Get("X-Amz-Date"))
	})

	t.Run("environment bearer rollback", func(t *testing.T) {
		t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "  environment-token  ")

		var request *http.Request
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req.Clone(req.Context())
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-oss-20b",
			Config{AWSRegion: "us-east-1"},
			option.WithHTTPClient(client),
			option.WithMaxRetries(0),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		require.NotNil(t, request)
		assert.Equal(t, "Bearer environment-token", request.Header.Get("Authorization"))
	})

	t.Run("SigV4 re-signs retries", func(t *testing.T) {
		var requests []*http.Request
		var bodies [][]byte
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests = append(requests, req.Clone(req.Context()))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			bodies = append(bodies, body)
			if len(requests) == 1 {
				resp := jsonHTTPResponse(req, http.StatusInternalServerError, `{"error":{"message":"retry","type":"server_error"}}`)
				resp.Header.Set("Retry-After", "0")
				return resp, nil
			}
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-5.6-luna",
			Config{
				AWSAccessKeyID:     "AKIDEXAMPLE",
				AWSSecretAccessKey: "secret",
				AWSSessionToken:    "session-token",
				AWSRegion:          "us-east-1",
			},
			option.WithHTTPClient(client),
			option.WithMaxRetries(1),
			option.WithHeader("X-Mantle-Test", "signed"),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{
			Prompt:  []provider.Message{provider.UserText("hi")},
			Headers: map[string]string{"X-Call-Signed": "call"},
		})
		require.NoError(t, err)
		require.Len(t, requests, 2)
		require.Len(t, bodies, 2)
		for i, request := range requests {
			assert.Equal(t, "https://bedrock-mantle.us-east-1.api.aws/openai/v1/responses", request.URL.String())
			authorization := request.Header.Get("Authorization")
			assert.Contains(t, authorization, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/")
			assert.Contains(t, authorization, "/us-east-1/bedrock-mantle/aws4_request")
			assert.Contains(t, strings.ToLower(authorization), "x-mantle-test")
			assert.Contains(t, strings.ToLower(authorization), "x-call-signed")
			assert.Equal(t, "call", request.Header.Get("X-Call-Signed"))
			assert.NotEmpty(t, request.Header.Get("X-Amz-Date"))
			assert.Equal(t, "session-token", request.Header.Get("X-Amz-Security-Token"))
			hash := sha256.Sum256(bodies[i])
			assert.Equal(t, hex.EncodeToString(hash[:]), request.Header.Get("X-Amz-Content-Sha256"))
		}
		assert.Equal(t, bodies[0], bodies[1])
	})

	t.Run("default AWS credential chain", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "ENVAKID")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "environment-secret")
		t.Setenv("AWS_SESSION_TOKEN", "environment-session")
		t.Setenv("AWS_REGION", "us-west-2")

		var request *http.Request
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req.Clone(req.Context())
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-oss-120b",
			Config{},
			option.WithHTTPClient(client),
			option.WithMaxRetries(0),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		require.NotNil(t, request)
		assert.Equal(t, "bedrock-mantle.us-west-2.api.aws", request.URL.Host)
		assert.Contains(t, request.Header.Get("Authorization"), "Credential=ENVAKID/")
		assert.Contains(t, request.Header.Get("Authorization"), "/us-west-2/bedrock-mantle/aws4_request")
		assert.Equal(t, "environment-session", request.Header.Get("X-Amz-Security-Token"))
	})

	t.Run("ambiguous explicit modes fail closed", func(t *testing.T) {
		_, err := NewResponses(
			t.Context(),
			"openai.gpt-5.6-luna",
			Config{
				APIKey:             "bearer",
				AWSAccessKeyID:     "AKIDEXAMPLE",
				AWSSecretAccessKey: "secret",
				AWSRegion:          "us-east-1",
			},
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})

	t.Run("invalid base URL fails closed", func(t *testing.T) {
		_, err := NewResponses(
			t.Context(),
			"openai.gpt-5.6-luna",
			Config{
				APIKey:    "bearer",
				AWSRegion: "us-east-1",
				BaseURL:   "://not-a-url",
			},
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BaseURL")
	})

	t.Run("request option cannot override protected route", func(t *testing.T) {
		transportCalls := 0
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			transportCalls++
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-5.6-luna",
			Config{
				APIKey:    "bearer",
				AWSRegion: "us-east-1",
				BaseURL:   "https://provider.example.test/openai/v1",
			},
			option.WithHTTPClient(client),
			option.WithBaseURL("https://override.example.test/v1"),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "provider routing cannot be overridden")
		assert.Zero(t, transportCalls)
	})
}

func TestNewResponses_NormalizesAWSSettings(t *testing.T) {
	t.Run("region", func(t *testing.T) {
		var request *http.Request
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req.Clone(req.Context())
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-oss-20b",
			Config{APIKey: "token", AWSRegion: "  us-east-1\n"},
			option.WithHTTPClient(client),
			option.WithMaxRetries(0),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		require.NotNil(t, request)
		assert.Equal(t, "bedrock-mantle.us-east-1.api.aws", request.URL.Host)
	})

	t.Run("profile", func(t *testing.T) {
		configFile := t.TempDir() + "/config"
		credentialsFile := t.TempDir() + "/credentials"
		require.NoError(t, os.WriteFile(configFile, []byte("[profile mantle-test]\nregion = us-east-2\n"), 0o600))
		require.NoError(t, os.WriteFile(credentialsFile, []byte("[mantle-test]\naws_access_key_id = PROFILEAKID\naws_secret_access_key = profile-secret\n"), 0o600))
		t.Setenv("AWS_CONFIG_FILE", configFile)
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsFile)
		t.Setenv("AWS_ACCESS_KEY_ID", "")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "")
		t.Setenv("AWS_SESSION_TOKEN", "")
		t.Setenv("AWS_REGION", "")
		t.Setenv("AWS_DEFAULT_REGION", "")
		t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
		t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")

		var request *http.Request
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req.Clone(req.Context())
			return jsonHTTPResponse(req, http.StatusOK, responseWithoutOutput), nil
		})}
		model, err := NewResponses(
			t.Context(),
			"openai.gpt-oss-120b",
			Config{AWSProfile: "  mantle-test\n"},
			option.WithHTTPClient(client),
			option.WithMaxRetries(0),
		)
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		require.NotNil(t, request)
		assert.Equal(t, "bedrock-mantle.us-east-2.api.aws", request.URL.Host)
		assert.Contains(t, request.Header.Get("Authorization"), "Credential=PROFILEAKID/")
	})
}

func TestNewResponses_NilContext(t *testing.T) {
	var ctx context.Context
	_, err := NewResponses(ctx, "openai.gpt-oss-20b", Config{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil context")
}

func TestNewResponses_ContextCancellationDuringSetup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := NewResponses(
		ctx,
		"openai.gpt-oss-20b",
		Config{
			AWSRegion: "us-east-1",
			AWSCredentialsProvider: aws.CredentialsProviderFunc(func(ctx context.Context) (aws.Credentials, error) {
				return aws.Credentials{}, ctx.Err()
			}),
		},
	)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestNewResponses_StreamAttributionAndMetadata(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader("event: response.created\n" +
				`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-5.6-luna","object":"response","status":"in_progress","output":[]}}` + "\n\n" +
				"event: response.output_item.added\n" +
				`data: {"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}` + "\n\n" +
				"event: response.output_text.delta\n" +
				`data: {"type":"response.output_text.delta","sequence_number":2,"output_index":0,"content_index":0,"item_id":"msg_1","delta":"answer","logprobs":[]}` + "\n\n" +
				"event: response.output_item.done\n" +
				`data: {"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"answer","annotations":[]}]}}` + "\n\n" +
				"event: response.completed\n" +
				`data: {"type":"response.completed","sequence_number":4,"response":{"id":"resp_123","created_at":1700000000,"model":"openai.gpt-5.6-luna","object":"response","status":"completed","output":[],"input_transformations":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}}}` + "\n\n")),
			Request: req,
		}, nil
	})}
	model, err := NewResponses(
		t.Context(),
		"openai.gpt-5.6-luna",
		Config{BaseURL: "https://provider.example.test/openai/v1", SkipAuth: true},
		option.WithHTTPClient(client),
		option.WithMaxRetries(0),
	)
	require.NoError(t, err)

	result, err := model.DoStream(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.NoError(t, err)

	var responseMetadata provider.StreamPart
	var textEnd provider.StreamPart
	var finish provider.StreamPart
	for part := range result.Stream {
		switch part.Type {
		case provider.PartResponseMeta:
			responseMetadata = part
		case provider.PartTextEnd:
			textEnd = part
		case provider.PartFinish:
			finish = part
		}
	}
	require.Equal(t, provider.PartResponseMeta, responseMetadata.Type)
	assert.Equal(t, "bedrock-mantle.responses", responseMetadata.Provider)
	require.Equal(t, provider.PartTextEnd, textEnd.Type)
	require.Contains(t, textEnd.ProviderMetadata, "openai")
	assert.NotContains(t, textEnd.ProviderMetadata, "bedrock-mantle.responses")
	require.Equal(t, provider.PartFinish, finish.Type)
	require.Contains(t, finish.ProviderMetadata, "openai")
	assert.NotContains(t, finish.ProviderMetadata, "bedrock-mantle.responses")
	assert.JSONEq(t, `{"responseId":"resp_123","inputTransformations":[]}`, string(finish.ProviderMetadata["openai"]))
}

func findInput(body map[string]any, itemType string) map[string]any {
	for _, item := range body["input"].([]any) {
		value := item.(map[string]any)
		if value["type"] == itemType {
			return value
		}
	}
	return nil
}

func jsonHTTPResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    request,
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

const responseWithMessage = `{
	"id":"resp_123",
	"created_at":1700000000,
	"model":"openai.gpt-5.6-luna",
	"object":"response",
	"status":"completed",
	"output":[{
		"type":"message",
		"id":"msg_1",
		"role":"assistant",
		"status":"completed",
		"content":[{"type":"output_text","text":"first answer","annotations":[]}]
	}],
	"input_transformations":[],
	"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}
}`

const responseWithoutOutput = `{
	"id":"resp_123",
	"created_at":1700000000,
	"model":"openai.gpt-5.6-luna",
	"object":"response",
	"status":"completed",
	"output":[],
	"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}
}`

func TestNewResponses_ReasoningSummaryOverrides(t *testing.T) {
	for _, modelID := range []string{"openai.gpt-6-luna", "openai.gpt-6-sol"} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct{ name, options, summary string }{
				{"unset", `{}`, "detailed"},
				{"null", `{"reasoningSummary":null}`, ""},
				{"auto", `{"reasoningSummary":"auto"}`, "auto"},
			} {
				mode := "generate"
				if stream {
					mode = "stream"
				}
				t.Run(modelID+"/"+mode+"/"+tc.name, func(t *testing.T) {
					expected := tc.summary
					if modelID == "openai.gpt-6-luna" && tc.name == "unset" {
						expected = ""
					}
					client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						var body map[string]any
						require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
						reasoning, ok := body["reasoning"].(map[string]any)
						require.True(t, ok)
						assert.Equal(t, "high", reasoning["effort"])
						if expected == "" {
							assert.NotContains(t, reasoning, "summary")
						} else {
							assert.Equal(t, expected, reasoning["summary"])
						}
						contentType := "application/json"
						response := `{"id":"resp_1","model":"gpt-6-luna","status":"completed","output":[]}`
						if stream {
							contentType = "text/event-stream"
							response = "data: " + `{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","model":"gpt-6-luna","status":"in_progress","output":[]}}` + "\n\n" +
								"data: " + `{"type":"response.completed","sequence_number":1,"response":{"id":"resp_1","model":"gpt-6-luna","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}` + "\n\n"
						}
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
					})}
					model, err := NewResponses(t.Context(), modelID,
						Config{BaseURL: "https://provider.example.test/openai/v1", SkipAuth: true}, option.WithHTTPClient(client))
					require.NoError(t, err)
					opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, Reasoning: provider.ReasoningHigh,
						ProviderOptions: provider.BuildProviderOptions(provider.RawProviderOption{Key: "openai", Raw: json.RawMessage(tc.options)})}
					if stream {
						result, err := model.DoStream(t.Context(), opts)
						require.NoError(t, err)
						for part := range result.Stream {
							assert.NotEqual(t, provider.PartError, part.Type)
						}
					} else {
						_, err := model.DoGenerate(t.Context(), opts)
						require.NoError(t, err)
					}
				})
			}
		}
	}
}

func TestNewResponses_StructuredOutputSelection(t *testing.T) {
	const body = `{"id":"response","model":"gpt","output":[{"type":"message","id":"draft","phase":"commentary","role":"assistant","content":[{"type":"output_text","text":"draft","annotations":[]}]},{"type":"message","id":"final","phase":"final_answer","role":"assistant","content":[{"type":"output_text","text":"{}","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`
	for _, format := range []*provider.ResponseFormat{nil, {Type: provider.ResponseFormatJSON}} {
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return jsonHTTPResponse(req, http.StatusOK, body), nil
		})}
		model, err := NewResponses(t.Context(), "openai.gpt-5.6-luna", Config{BaseURL: "https://provider.example.test/openai/v1", SkipAuth: true}, option.WithHTTPClient(client))
		require.NoError(t, err)
		got, err := model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, ResponseFormat: format})
		require.NoError(t, err)
		if format == nil {
			assert.Nil(t, got.StructuredOutputText)
		} else {
			assert.Equal(t, new("{}"), got.StructuredOutputText)
		}
		require.Len(t, got.Content, 2)
		assert.Equal(t, "draft", got.Content[0].Text)
		assert.Equal(t, "{}", got.Content[1].Text)
	}
}
