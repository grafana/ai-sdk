package v4

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnaryStructuredOutputSelection(t *testing.T) {
	schema := compileWireSchema(t, unarySuccessSchemaJSON)
	for _, value := range []*string{nil, new(""), new(`{"ok":true}`)} {
		result := validGenerateResult()
		result.Content = []provider.GenerateContentPart{{Type: provider.ContentText, Text: "draft"}, {Type: provider.ContentText, Text: `{"ok":true}`}}
		result.StructuredOutputText = value
		mapped, err := mapUnarySuccess(result)
		require.NoError(t, err)
		body, ok := marshalUnarySuccess(mapped)
		require.True(t, ok)
		require.NoError(t, schema.Validate(body))
		var got map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &got))
		if value == nil {
			assert.NotContains(t, got, "structuredOutputText")
		} else {
			encoded, err := json.Marshal(*value)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), string(got["structuredOutputText"]))
		}
		assert.JSONEq(t, `[{"type":"text","text":"draft"},{"type":"text","text":"{\"ok\":true}"}]`, string(got["content"]))
		for _, invalid := range []string{"null", "1", "{}", "[]", "false"} {
			got["structuredOutputText"] = json.RawMessage(invalid)
			malformed, err := json.Marshal(got)
			require.NoError(t, err)
			assert.Error(t, schema.Validate(malformed))
		}
	}
	result := validGenerateResult()
	result.StructuredOutputText = new(string([]byte{0xff}))
	_, err := mapUnarySuccess(result)
	assert.ErrorIs(t, err, errInvalidUnarySuccess)
}
