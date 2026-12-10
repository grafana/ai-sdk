package gateway

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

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

	for _, route := range []struct {
		name, base, model string
		provider          *fakeAnthropic
	}{
		{name: "namespace", base: h.url("v1/"), model: "public", provider: h.anthropic},
		{name: "catalog", base: h.catalogURL("v1/"), model: "team", provider: native},
	} {
		t.Run(route.name, func(t *testing.T) {
			client := openai.NewClient(option.WithBaseURL(route.base), option.WithAPIKey(token), option.WithMaxRetries(0))
			params := responses.ResponseNewParams{
				Model:           route.model,
				Input:           responses.ResponseNewParamsInputUnion{OfString: openai.String("hi")},
				Store:           openai.Bool(false),
				MaxOutputTokens: openai.Int(16),
			}

			before := route.provider.requests.Load()
			got, err := client.Responses.New(t.Context(), params)
			require.NoError(t, err)
			assert.Equal(t, "completed", string(got.Status))
			assert.NotEmpty(t, got.OutputText())
			require.Equal(t, before+1, route.provider.requests.Load())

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
			assert.NotEmpty(t, text)

			_, err = client.Responses.New(t.Context(), responses.ResponseNewParams{Model: route.model, Input: params.Input})
			var apiErr *openai.Error
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			assert.Equal(t, "store", apiErr.Param)
		})
	}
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
	defer response.Body.Close()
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
