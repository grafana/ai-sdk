package conformance

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/output"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUIConformance_PartialOutputEquality(t *testing.T) {
	data, err := os.ReadFile("ui/partial-output-equality/vectors.json")
	require.NoError(t, err)
	var vectors []struct {
		Name   string
		Deltas []string
		Go     []string
	}
	require.NoError(t, json.Unmarshal(data, &vectors))
	require.NotEmpty(t, vectors)
	for _, tc := range vectors {
		t.Run(tc.Name, func(t *testing.T) {
			result := aisdk.StreamText(t.Context(), partialEqualityModel(tc.Deltas...),
				aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(output.JSON()))
			var text strings.Builder
			for part := range result.FullStream() {
				if delta, ok := part.(aisdk.StreamTextDelta); ok {
					text.WriteString(delta.Text)
				}
			}

			var partials []string
			for partial := range result.PartialOutputStream() {
				partials = append(partials, string(partial))
			}
			assert.Equal(t, tc.Go, partials)
			assert.Equal(t, strings.Join(tc.Deltas, ""), text.String())
			assert.NoError(t, result.OutputError())
		})
	}
}

func TestUIConformance_PartialOutputEqualityKeepsElementProgress(t *testing.T) {
	s, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"integer"}`))
	require.NoError(t, err)
	out, err := output.Array[uint64](s)
	require.NoError(t, err)
	model := partialEqualityModel(`{"elements":[9007199254740992,0]`, `,"elements":[9007199254740993,0]`, `}`)
	result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(out))
	for range result.FullStream() {
	}
	var partials, elements []string
	for partial := range result.PartialOutputStream() {
		partials = append(partials, string(partial))
	}
	for element := range result.ElementStream() {
		elements = append(elements, string(element))
	}
	assert.Equal(t, []string{`[9007199254740992]`, `[9007199254740993]`, `[9007199254740993,0]`}, partials)
	assert.Equal(t, []string{`9007199254740992`, `0`}, elements)
	require.NoError(t, result.ElementStreamError())
	require.NoError(t, result.OutputError())
	assert.Equal(t, []uint64{9007199254740993, 0}, result.OutputValue())
}

type invalidPartialOutput struct{ *output.JSONOutput }

func (invalidPartialOutput) ParsePartial(text string) (any, bool) {
	snapshot, ok := map[string]string{"a": "1", "ab": "9 2", "abc": "9\v", "abcd": " 1 ", "abcde": "2"}[text]
	return json.RawMessage(snapshot), ok
}

func TestUIConformance_PartialOutputEqualitySkipsInvalidSnapshots(t *testing.T) {
	result := aisdk.StreamText(t.Context(), partialEqualityModel("a", "b", "c", "d", "e"),
		aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(invalidPartialOutput{output.JSON()}))
	var deltas, partials []string
	for part := range result.FullStream() {
		if delta, ok := part.(aisdk.StreamTextDelta); ok {
			deltas = append(deltas, delta.Text)
		}
	}
	for partial := range result.PartialOutputStream() {
		partials = append(partials, string(partial))
	}
	assert.Equal(t, []string{"1", "2"}, partials)
	assert.Equal(t, []string{"a", "bcde"}, deltas)
}

func partialEqualityModel(deltas ...string) uiFixtureModel {
	const id = "text-1"
	parts := []provider.StreamPart{{Type: provider.PartTextStart, ID: id}}
	for _, delta := range deltas {
		parts = append(parts, provider.StreamPart{Type: provider.PartTextDelta, ID: id, Delta: delta})
	}
	parts = append(parts, provider.StreamPart{Type: provider.PartTextEnd, ID: id},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}})
	return uiFixtureModel{parts: parts}
}
