package openaicompatible

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertUsage_CacheWriteTokens(t *testing.T) {
	for _, tc := range []struct {
		name, details string
		noCache       int
		cacheRead     int
		cacheWrite    *int
	}{
		{"write only", `{"cache_write_tokens":40}`, 60, 0, ptr(40)},
		{"read and write", `{"cached_tokens":30,"cache_write_tokens":40}`, 30, 30, ptr(40)},
		{"zero", `{"cache_write_tokens":0}`, 100, 0, ptr(0)},
		{"null", `{"cache_write_tokens":null}`, 100, 0, nil},
		{"absent", `{}`, 100, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var usage openAIUsage
			require.NoError(t, json.Unmarshal([]byte(`{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":`+tc.details+`}`), &usage))

			got := convertUsage(&usage).InputTokens

			assert.Equal(t, ptr(100), got.Total)
			assert.Equal(t, ptr(tc.noCache), got.NoCache)
			assert.Equal(t, ptr(tc.cacheRead), got.CacheRead)
			assert.Equal(t, tc.cacheWrite, got.CacheWrite)
		})
	}
}

func TestModel_CacheWriteTokens(t *testing.T) {
	const usage = `"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":30,"cache_write_tokens":40}}`
	call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}}
	assertUsage := func(t *testing.T, got provider.Usage) {
		t.Helper()
		assert.Equal(t, ptr(30), got.InputTokens.NoCache)
		assert.Equal(t, ptr(30), got.InputTokens.CacheRead)
		assert.Equal(t, ptr(40), got.InputTokens.CacheWrite)
	}
	newModel := func(t *testing.T, body string) provider.LanguageModel {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := fmt.Fprint(w, body)
			assert.NoError(t, err)
		}))
		t.Cleanup(server.Close)
		return New("test", WithBaseURL(server.URL))
	}

	t.Run("generate", func(t *testing.T) {
		m := newModel(t, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],`+usage+`}`)

		result, err := m.DoGenerate(t.Context(), call)

		require.NoError(t, err)
		assertUsage(t, result.Usage)
	})

	t.Run("stream", func(t *testing.T) {
		m := newModel(t, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],`+usage+"}\n\ndata: [DONE]\n\n")

		result, err := m.DoStream(t.Context(), call)

		require.NoError(t, err)
		finishes := 0
		for part := range result.Stream {
			if part.Type == provider.PartFinish {
				finishes++
				require.NotNil(t, part.Usage)
				assertUsage(t, *part.Usage)
			}
		}
		assert.Equal(t, 1, finishes)
	})
}
