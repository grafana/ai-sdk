package provider

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateContentPart_WireInputPresence(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind GenerateContentType
		in   json.RawMessage
		want json.RawMessage
	}{
		{"empty tool input", ContentToolCall, nil, json.RawMessage(`""`)},
		{"tool input string retains whitespace and escapes", ContentToolCall, json.RawMessage(" { \"k\": \"\\u2028\" } \n"), json.RawMessage(`" { \"k\": \"\\u2028\" } \n"`)},
		{"other part omits nil input", ContentCustom, nil, nil},
		{"other part emits raw input", ContentCustom, json.RawMessage(`{"n":9007199254740993}`), json.RawMessage(`{"n":9007199254740993}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dynamic := false
			data, err := json.Marshal(GenerateContentPart{Type: tc.kind, Input: tc.in, Dynamic: &dynamic})
			require.NoError(t, err)
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &fields))
			assert.Equal(t, tc.want, fields["input"])
			assert.Equal(t, "false", string(fields["dynamic"]))
			assert.NotContains(t, fields, "preliminary")
		})
	}
}
