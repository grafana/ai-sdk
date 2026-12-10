package grafana

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestDecodeGenerate_StructuredOutputSelection(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      *string
		invalid   bool
	}{
		{"absent", "", nil, false},
		{"selected", `,"structuredOutputText":"{}"`, new("{}"), false},
		{"empty", `,"structuredOutputText":""`, new(""), false},
		{"null", `,"structuredOutputText":null`, nil, true},
		{"number", `,"structuredOutputText":1`, nil, true},
		{"object", `,"structuredOutputText":{}`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := decodeGenerate([]byte(strings.TrimSuffix(unaryFixture, "}") + tc.raw + "}"))
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, result.StructuredOutputText)
			require.Len(t, result.Content, 2)
			assert.Equal(t, "hello", result.Content[0].Text)
		})
	}
}
