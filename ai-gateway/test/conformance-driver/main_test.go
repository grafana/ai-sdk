package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChatRequestMode_StreamAssistantContent(t *testing.T) {
	for _, tc := range []struct {
		name, field, defaultWire, driverWire string
	}{
		{name: "omitted"},
		{name: "explicit null", field: `,"content":null`, driverWire: "null"},
		{name: "text", field: `,"content":"hello"`, defaultWire: `"hello"`, driverWire: `"hello"`},
		{name: "text parts", field: `,"content":[{"type":"text","text":"hello"}]`, defaultWire: `[{"text":"hello","type":"text"}]`, driverWire: `[{"text":"hello","type":"text"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type outbound struct {
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
				Err error `json:"-"`
			}
			observed := make(chan outbound, 2)
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var value outbound
				value.Err = json.NewDecoder(req.Body).Decode(&value)
				observed <- value
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(host.Close)
			body := []byte(`{"model":"fixture","stream":true,"messages":[{"role":"user","content":"public"},{"role":"assistant","tool_calls":[{"id":"call_observed","type":"function","function":{"name":"echo","arguments":"{}"}}]` + tc.field + `}]}`)
			var params openai.ChatCompletionNewParams
			require.NoError(t, json.Unmarshal(body, &params))
			var mode chatRequestMode
			require.NoError(t, json.Unmarshal(body, &mode))
			client := openai.NewClient(option.WithBaseURL(host.URL+"/v1/"), option.WithAPIKey("synthetic"), option.WithMaxRetries(0))
			streamChat(t.Context(), client, params, nil)
			streamChat(t.Context(), client, params, nil, mode.streamOptions()...)
			for _, expected := range []string{tc.defaultWire, tc.driverWire} {
				select {
				case result := <-observed:
					require.NoError(t, result.Err)
					require.Len(t, result.Messages, 2)
					assert.Equal(t, "assistant", result.Messages[1].Role)
					actual := string(result.Messages[1].Content)
					if expected == "" {
						assert.Empty(t, actual)
					} else {
						assert.JSONEq(t, expected, actual)
					}
				default:
					t.Fatal("SDK did not send a request")
				}
			}
		})
	}
}
