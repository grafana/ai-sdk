package responses

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/provider"
)

func TestEncoder_LongTextIsLinear(t *testing.T) {
	r, err := mapRequest([]byte(body("")))
	require.NoError(t, err)
	e := newEncoder(r, newResponse("resp_x", "m", 0))
	require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartTextStart, ID: "t"}))
	const deltas = 32768
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range deltas {
		require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartTextDelta, ID: "t", Delta: "aaaa"}))
		e.take()
	}
	runtime.ReadMemStats(&after)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "allocation must be linear in output size")
	require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartTextEnd, ID: "t"}))
	require.Equal(t, 4*deltas, len(e.resp.Output[0].(*messageOutput).Content[0].Text))
}

func TestEncoder_LongReasoningIsLinear(t *testing.T) {
	r, err := mapRequest([]byte(body("")))
	require.NoError(t, err)
	e := newEncoder(r, newResponse("resp_x", "m", 0))
	require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartReasoningStart, ID: "r"}))
	const deltas = 32768
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range deltas {
		require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartReasoningDelta, ID: "r", Delta: "aaaa"}))
		e.take()
	}
	runtime.ReadMemStats(&after)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "allocation must be linear in reasoning size")
	require.NoError(t, e.consume(provider.StreamPart{Type: provider.PartReasoningEnd, ID: "r"}))
}

func TestEncoder_FailureKeepsOpenItems(t *testing.T) {
	r, err := mapRequest([]byte(body("")))
	require.NoError(t, err)
	parts := []provider.StreamPart{
		{Type: provider.PartTextStart, ID: "t"},
		{Type: provider.PartTextDelta, ID: "t", Delta: "ab"},
	}
	e := newEncoder(r, newResponse("resp_x", "m", 0))
	for _, p := range parts {
		require.NoError(t, e.consume(p))
	}
	e.fail(502)
	require.Equal(t, "ab", e.resp.Output[0].(*messageOutput).Content[0].Text)
	require.Nil(t, e.resp.Usage)

	e = newEncoder(r, newResponse("resp_x", "m", 0))
	for _, p := range []provider.StreamPart{
		{Type: provider.PartReasoningStart, ID: "r"},
		{Type: provider.PartReasoningDelta, ID: "r", Delta: "think"},
	} {
		require.NoError(t, e.consume(p))
	}
	e.fail(502)
	require.Equal(t, "think", e.resp.Output[0].(*reasoningOutput).Summary[0].Text)

	r, err = mapRequest([]byte(body(`,"tools":[` + weatherTool + `]`)))
	require.NoError(t, err)
	e = newEncoder(r, newResponse("resp_x", "m", 0))
	for _, p := range []provider.StreamPart{
		{Type: provider.PartToolInputStart, ID: "c", ToolName: "weather"},
		{Type: provider.PartToolInputDelta, ID: "c", Delta: `{"ci`},
	} {
		require.NoError(t, e.consume(p))
	}
	e.fail(502)
	require.Equal(t, `{"ci`, e.resp.Output[0].(*functionCallOutput).Arguments)
}

func TestMapUsage_CacheBounds(t *testing.T) {
	_, err := mapUsage(provider.Usage{InputTokens: provider.InputTokenUsage{Total: ptr(10), CacheRead: ptr(8), CacheWrite: ptr(8)}, OutputTokens: provider.OutputTokenUsage{Total: ptr(1)}})
	require.Error(t, err)
	got, err := mapUsage(provider.Usage{InputTokens: provider.InputTokenUsage{Total: ptr(10), CacheWrite: ptr(5)}, OutputTokens: provider.OutputTokenUsage{Total: ptr(1)}})
	require.NoError(t, err)
	require.Equal(t, 5, got.InputDetails.CacheWriteTokens)
}
