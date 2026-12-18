package grafana

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
)

func consumeStream(ctx context.Context, body io.ReadCloser, parts chan<- provider.StreamPart, includeRaw bool) {
	defer close(parts)
	var closeOnce sync.Once
	closeBody := func() { closeOnce.Do(func() { _ = body.Close() }) }
	stop := context.AfterFunc(ctx, closeBody)
	defer stop()
	defer closeBody()
	reader := sse.NewReader(body)
	send := func(part provider.StreamPart) bool {
		if ctx.Err() != nil {
			return false
		}
		select {
		case parts <- part:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for {
		data, err := reader.Next()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			retryable := true
			api := provider.NewAPICallError(provider.APICallErrorOptions{Message: "grafana: stream read failed", StatusCode: 200, Cause: err, IsRetryable: &retryable})
			send(provider.StreamPart{Type: provider.PartError, APICallError: api})
			return
		}
		if bytes.Equal(data, []byte("[DONE]")) {
			continue
		}
		part, err := decodeStreamPart(data)
		if err != nil {
			api := protocolError("grafana: invalid stream event", 200, err)
			send(provider.StreamPart{Type: provider.PartError, APICallError: api})
			return
		}
		if part.Type == provider.PartRaw && !includeRaw {
			continue
		}
		if !send(part) {
			return
		}
	}
}
