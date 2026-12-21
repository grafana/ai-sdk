package messages

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_RecordedStopSequence(t *testing.T) {
	response, err := os.ReadFile("../../../test/conformance/testdata/inbound/anthropic/recorded/messages-stop-sequence/input.response.json")
	require.NoError(t, err)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(response)
	}))
	t.Cleanup(backend.Close)
	model := anthropic.New("test", "claude-haiku-4-5-20251001", anthropic.WithRequestOptions(option.WithBaseURL(backend.URL), option.WithMaxRetries(0)))
	gateway := httptest.NewServer(settingsHandler(t, execution.Translate(model, execution.Target{Type: execution.TargetAnthropic})))
	t.Cleanup(gateway.Close)

	client := anthropicsdk.NewClient(option.WithBaseURL(gateway.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))
	msg, err := client.Messages.New(t.Context(), anthropicsdk.MessageNewParams{
		Model: "alias", MaxTokens: 64, StopSequences: []string{"END_BOOKMARK"},
		Messages: []anthropicsdk.MessageParam{anthropicsdk.NewUserMessage(anthropicsdk.NewTextBlock("Write a short sentence about a bookmark. Then append the marker END_BOOKMARK."))},
	})
	require.NoError(t, err)
	assert.Equal(t, anthropicsdk.StopReasonStopSequence, msg.StopReason)
	assert.Equal(t, "END_BOOKMARK", msg.StopSequence)
}

func TestMatchedStopSequence_EmptyString(t *testing.T) {
	metadata := provider.ProviderMetadata{"anthropic": json.RawMessage(`{"stopSequence":""}`)}
	assert.Nil(t, matchedStopSequence(stopReasonStopSequence, metadata, []string{""}))
}

func TestHandler_StreamStopSequence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rawReason string
		namespace string
		metadata  string
		delta     string
	}{
		{"Anthropic match", "stop_sequence", "anthropic", `{"stopSequence":"END_BOOKMARK"}`, `{"stop_reason":"stop_sequence","stop_sequence":"END_BOOKMARK"}`},
		{"Bedrock match", "stop_sequence", "amazonBedrock", `{"stopSequence":"END_BOOKMARK"}`, `{"stop_reason":"stop_sequence","stop_sequence":"END_BOOKMARK"}`},
		{"missing", "stop_sequence", "anthropic", `{}`, `{"stop_reason":"stop_sequence","stop_sequence":null}`},
		{"unmatched", "stop_sequence", "anthropic", `{"stopSequence":"unknown"}`, `{"stop_reason":"stop_sequence","stop_sequence":null}`},
		{"malformed", "stop_sequence", "anthropic", `{"stopSequence":42}`, `{"stop_reason":"stop_sequence","stop_sequence":null}`},
		{"unrelated finish", "end_turn", "anthropic", `{"stopSequence":"END_BOOKMARK"}`, `{"stop_reason":"end_turn","stop_sequence":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := testHandler(t, &fakeModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				last := finish(provider.FinishReasonStop)
				last.FinishReason.Raw = tc.rawReason
				last.ProviderMetadata = provider.ProviderMetadata{tc.namespace: json.RawMessage(tc.metadata)}
				return streamOf(last), nil
			}})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"alias","max_tokens":64,"stream":true,"stop_sequences":["OTHER","END_BOOKMARK"],"messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), `"delta":`+tc.delta)
			assert.Contains(t, w.Body.String(), "event: message_stop\n")
		})
	}
}
