package messages

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/require"
)

func loadFirstProviderStream(t *testing.T, fixture string) []provider.StreamPart {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "test", "conformance", fixture, "expected-provider-parts.jsonl"))
	require.NoError(t, err)
	var golden struct {
		Parts []provider.StreamPart `json:"parts"`
	}
	require.NoError(t, json.NewDecoder(bytes.NewReader(data)).Decode(&golden))
	require.NotEmpty(t, golden.Parts)
	return golden.Parts
}
