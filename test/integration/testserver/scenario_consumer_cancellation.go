package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"

	aisdk "github.com/grafana/ai-sdk"
)

type consumerCancellationProbe struct {
	finished chan aisdk.UIMessageStreamOnFinishState
	exited   atomic.Bool
}

var consumerCancellationProbes sync.Map

func init() { registerScenario("consumer-cancellation", handleConsumerCancellation) }

func handleConsumerCancellation(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("status") == "1" {
		value, ok := consumerCancellationProbes.Load(id)
		if !ok {
			http.Error(w, "unknown id", http.StatusNotFound)
			return
		}
		probe := value.(*consumerCancellationProbe)
		select {
		case state := <-probe.finished:
			consumerCancellationProbes.Delete(id)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"isCancelled": state.IsCancelled, "isAborted": state.IsAborted,
				"responseMessage": state.ResponseMessage, "producerExited": probe.exited.Load(),
			})
		case <-r.Context().Done():
		}
		return
	}
	probe := &consumerCancellationProbe{finished: make(chan aisdk.UIMessageStreamOnFinishState, 1)}
	consumerCancellationProbes.Store(id, probe)
	exited := make(chan struct{})
	stream := aisdk.CreateUIMessageStreamWithContext(r.Context(), aisdk.CreateUIMessageStreamParams{
		Execute: func(writer *aisdk.UIMessageStreamWriter) error {
			defer close(exited)
			defer probe.exited.Store(true)
			for _, chunk := range []aisdk.UIMessageChunk{
				aisdk.StartChunk("consumer-message"),
				{Type: aisdk.ChunkTextStart, ID: "text"},
				aisdk.TextDeltaChunk("text", "Partial response"),
			} {
				if err := writer.Write(chunk); err != nil {
					return err
				}
			}
			<-writer.Context().Done()
			return writer.Context().Err()
		},
		OnFinish: func(state aisdk.UIMessageStreamOnFinishState) {
			<-exited
			probe.finished <- state
		},
	})
	_ = aisdk.PipeUIMessageStreamToResponse(w, stream)
}
