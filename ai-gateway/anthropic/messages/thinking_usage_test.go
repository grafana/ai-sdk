package messages

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_ThinkingTokenUsage(t *testing.T) {
	for _, tc := range []struct {
		fixture  string
		output   int64
		thinking *int64
	}{
		{fixture: "usage-thinking-tokens", output: 22, thinking: ptr(int64(11))},
		{fixture: "thinking-text", output: 459, thinking: ptr(int64(259))},
		{fixture: "simple-text", output: 7},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			parts := loadFirstProviderStream(t, "anthropic/recorded/"+tc.fixture)
			final := parts[len(parts)-1]
			require.Equal(t, provider.PartFinish, final.Type)
			require.NotNil(t, final.Usage)
			server := httptest.NewServer(testHandler(t, &fakeModel{
				generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
					result := textResult()
					result.Usage = *final.Usage
					return result, nil
				},
				stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return streamOf(parts...), nil
				},
			}))
			t.Cleanup(server.Close)
			client := anthropicsdk.NewClient(option.WithBaseURL(server.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))
			params := anthropicsdk.MessageNewParams{
				Model: "alias", MaxTokens: 512,
				Messages: []anthropicsdk.MessageParam{anthropicsdk.NewUserMessage(anthropicsdk.NewTextBlock("hi"))},
			}
			check := func(t *testing.T, usage anthropicsdk.Usage) {
				t.Helper()
				assert.Equal(t, tc.output, usage.OutputTokens)
				if tc.thinking == nil {
					assert.False(t, usage.JSON.OutputTokensDetails.Valid())
				} else {
					assert.True(t, usage.OutputTokensDetails.JSON.ThinkingTokens.Valid())
					assert.Equal(t, *tc.thinking, usage.OutputTokensDetails.ThinkingTokens)
				}
			}

			t.Run("unary", func(t *testing.T) {
				msg, err := client.Messages.New(t.Context(), params)
				require.NoError(t, err)
				check(t, msg.Usage)
			})
			t.Run("stream", func(t *testing.T) {
				stream := client.Messages.NewStreaming(t.Context(), params)
				t.Cleanup(func() { assert.NoError(t, stream.Close()) })
				var msg anthropicsdk.Message
				var seenDelta bool
				for stream.Next() {
					event := stream.Current()
					if event.Type == "message_delta" {
						seenDelta = true
						assert.Equal(t, tc.thinking != nil, event.Usage.JSON.OutputTokensDetails.Valid())
					}
					require.NoError(t, msg.Accumulate(event))
				}
				require.NoError(t, stream.Err())
				assert.True(t, seenDelta)
				assert.Equal(t, anthropicsdk.StopReasonEndTurn, msg.StopReason)
				check(t, msg.Usage)
			})
		})
	}
}

func TestUsage_ExplicitThinkingZero(t *testing.T) {
	var got usage
	got.update(provider.Usage{OutputTokens: provider.OutputTokenUsage{Reasoning: ptr(11)}})
	got.update(provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: ptr(22)}})
	before, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"input_tokens":0,"output_tokens":22,"output_tokens_details":{"thinking_tokens":11}}`, string(before))

	got.update(provider.Usage{OutputTokens: provider.OutputTokenUsage{Reasoning: ptr(0)}})
	after, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"input_tokens":0,"output_tokens":22,"output_tokens_details":{"thinking_tokens":0}}`, string(after))
}
