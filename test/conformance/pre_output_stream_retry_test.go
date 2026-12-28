package conformance

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUIConformance_PreOutputStreamRetry(t *testing.T) {
	fixtureDir := filepath.Join("ui", "pre-output-stream-retry")
	failed := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-1.jsonl"))
	recovered := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-2.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))

	tests := map[string]struct {
		attempts [][]provider.StreamPart
	}{
		"clean":     {attempts: [][]provider.StreamPart{recovered}},
		"recovered": {attempts: [][]provider.StreamPart{failed, recovered}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var calls int
			result := aisdk.StreamText(t.Context(), uiFixtureModel{steps: tc.attempts, calls: &calls},
				aisdk.WithModelMessages(provider.UserText("test")),
			)
			var actual []map[string]any
			for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
				data, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				actual = append(actual, decoded)
			}

			require.NoError(t, result.Err())
			assert.Equal(t, len(tc.attempts), calls)
			assert.Equal(t, expected, actual)
		})
	}
}
