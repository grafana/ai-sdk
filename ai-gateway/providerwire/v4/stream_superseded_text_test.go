package v4

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamingSupersededText(t *testing.T) {
	stop := segmentFinish(provider.FinishReasonStop, 8, 3, "", "")
	start := func(id string) provider.StreamPart { return provider.StreamPart{Type: provider.PartTextStart, ID: id} }
	delta := func(id, text string) provider.StreamPart {
		return provider.StreamPart{Type: provider.PartTextDelta, ID: id, Delta: text}
	}
	end := func(id string) provider.StreamPart { return provider.StreamPart{Type: provider.PartTextEnd, ID: id} }
	const internal = "internal_error"

	for _, tc := range []struct {
		name   string
		parts  []provider.StreamPart
		frames []string
		codes  []string
	}{
		{
			name:   "later start retires the open block without a synthesized end",
			parts:  []provider.StreamPart{start("0"), delta("0", "preamble"), start("1"), delta("1", "{}"), end("1"), stop},
			frames: []string{"stream-start", "text-start", "text-delta", "text-start", "text-delta", "text-end", "finish"},
		},
		{
			name:   "chain of retired blocks",
			parts:  []provider.StreamPart{start("0"), delta("0", "a"), start("1"), delta("1", "b"), start("2"), delta("2", "c"), end("2"), stop},
			frames: []string{"stream-start", "text-start", "text-delta", "text-start", "text-delta", "text-start", "text-delta", "text-end", "finish"},
		},
		{
			name: "retired IDs are free in the next segment",
			parts: append(append([]provider.StreamPart{start("0"), start("1"), end("1"), stop, segmentMeta("msg_2")},
				segmentText("0", "again")...), stop),
			frames: []string{"stream-start", "text-start", "text-start", "text-end", "finish", "response-metadata", "text-start", "text-delta", "text-end", "finish"},
		},
		{
			name:   "delta for a retired block",
			parts:  []provider.StreamPart{start("0"), start("1"), delta("0", "late")},
			frames: []string{"stream-start", "text-start", "text-start", "error"},
			codes:  []string{internal},
		},
		{
			name:   "end for a retired block",
			parts:  []provider.StreamPart{start("0"), start("1"), end("1"), end("0")},
			frames: []string{"stream-start", "text-start", "text-start", "text-end", "error"},
			codes:  []string{internal},
		},
		{
			name:   "retired ID reused in its segment",
			parts:  []provider.StreamPart{start("0"), start("1"), end("1"), start("0")},
			frames: []string{"stream-start", "text-start", "text-start", "text-end", "error"},
			codes:  []string{internal},
		},
		{
			name:   "empty ID retires nothing",
			parts:  []provider.StreamPart{start("0"), start("")},
			frames: []string{"stream-start", "text-start", "error"},
			codes:  []string{internal},
		},
		{
			name:   "finish with the newest block open",
			parts:  []provider.StreamPart{start("0"), start("1"), delta("1", "{}"), stop},
			frames: []string{"stream-start", "text-start", "text-start", "text-delta", "error"},
			codes:  []string{internal},
		},
		{
			name:   "finish with an unended block and no newer one",
			parts:  []provider.StreamPart{start("0"), delta("0", "partial"), stop},
			frames: []string{"stream-start", "text-start", "text-delta", "error"},
			codes:  []string{internal},
		},
		{
			name:   "metadata with the newest block open",
			parts:  []provider.StreamPart{start("0"), start("1"), segmentMeta("msg_2")},
			frames: []string{"stream-start", "text-start", "text-start", "error"},
			codes:  []string{internal},
		},
		{
			name:   "open reasoning blocks the finish after retirement",
			parts:  []provider.StreamPart{start("0"), start("1"), end("1"), {Type: provider.PartReasoningStart, ID: "r"}, stop},
			frames: []string{"stream-start", "text-start", "text-start", "text-end", "reasoning-start", "error"},
			codes:  []string{internal},
		},
		{
			name: "open tool input blocks the finish after retirement",
			parts: []provider.StreamPart{start("0"), start("1"), end("1"),
				{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup"}, stop},
			frames: []string{"stream-start", "text-start", "text-start", "text-end", "tool-input-start", "error"},
			codes:  []string{internal},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := serveSegmentParts(t, false, tc.parts...)
			assert.Equal(t, tc.frames, segmentFrameTypes(t, body))
			assert.Equal(t, tc.codes, segmentErrorCodes(t, body))
		})
	}

	t.Run("frames carry the provider parts unchanged", func(t *testing.T) {
		body := serveSegmentParts(t, false, start("0"), delta("0", "preamble"), start("1"), delta("1", `{"value":"test"}`), end("1"), stop)
		require.Contains(t, body, `data: {"type":"text-start","id":"0"}`+"\n\n"+`data: {"type":"text-delta","id":"0","delta":"preamble"}`+"\n\n"+`data: {"type":"text-start","id":"1"}`+"\n\n")
		assert.NotContains(t, body, `{"type":"text-end","id":"0"}`)
	})

	t.Run("fallback commits to the candidate that streams", func(t *testing.T) {
		failing := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return nil, errors.New("candidate unavailable")
		}}
		streaming := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(start("0"), delta("0", "preamble"), start("1"), delta("1", "{}"), end("1"), stop)}, nil
		}}
		chain, err := fallback.New(failing, streaming)
		require.NoError(t, err)
		chain.WithDecider(func(error) bool { return true })
		resolver := &recordingResolver{resolved: catalog.ResolvedModel{ID: "canonical/model", Model: chain}}
		created, err := newWireHandler(execution.Config{Selector: execution.CatalogSelector(resolver), Limits: testLimits()})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		created.ServeHTTP(recorder, segmentRequest(false))
		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, []string{"stream-start", "text-start", "text-delta", "text-start", "text-delta", "text-end", "finish"}, segmentFrameTypes(t, recorder.Body.String()))
		assert.Equal(t, 1, failing.streamCalls)
		assert.Equal(t, 1, streaming.streamCalls)
	})
}
