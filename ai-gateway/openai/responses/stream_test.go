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
