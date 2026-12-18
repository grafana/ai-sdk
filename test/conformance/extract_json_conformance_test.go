package conformance

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/require"
)

func TestUIConformance_ExtractJSON(t *testing.T) {
	type textProjection struct {
		Lifecycle []string `json:"lifecycle"`
		Text      []string `json:"text"`
	}
	var inputs map[string][]provider.StreamPart
	var expected map[string]textProjection
	for path, target := range map[string]any{
		"ui/extract-json/input.json":    &inputs,
		"ui/extract-json/expected.json": &expected,
	} {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, target))
	}

	for _, tc := range []struct {
		name      string
		transform func(string) string
	}{
		{name: "default"},
		{name: "custom", transform: func(text string) string {
			return strings.TrimSuffix(strings.TrimPrefix(text, "PREFIX"), "SUFFIX")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, inputs, tc.name)
			require.Contains(t, expected, tc.name)
			parts := append(inputs[tc.name], provider.StreamPart{
				Type:         provider.PartFinish,
				FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop},
				Usage:        &provider.Usage{},
			})
			model := middleware.WrapLanguageModel(uiFixtureModel{parts: parts}, middleware.ExtractJSON(middleware.ExtractJSONOptions{Transform: tc.transform}))
			result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("Generate JSON")))
			var actual textProjection
			var ids []string
			text := make(map[string]*strings.Builder)
			for chunk := range result.ToUIMessageStream() {
				wire, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded aisdk.UIMessageChunk
				require.NoError(t, json.Unmarshal(wire, &decoded))
				switch decoded.Type {
				case aisdk.ChunkTextStart:
					ids = append(ids, decoded.ID)
					text[decoded.ID] = &strings.Builder{}
					actual.Lifecycle = append(actual.Lifecycle, "start:"+decoded.ID)
				case aisdk.ChunkTextDelta:
					require.Contains(t, text, decoded.ID)
					text[decoded.ID].WriteString(decoded.Delta)
				case aisdk.ChunkTextEnd:
					actual.Lifecycle = append(actual.Lifecycle, "end:"+decoded.ID)
				}
			}
			require.NoError(t, result.Err())
			for _, id := range ids {
				actual.Text = append(actual.Text, text[id].String())
			}
			require.Equal(t, expected[tc.name], actual)
		})
	}
}
