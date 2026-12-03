package grafana

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	"github.com/grafana/ai-sdk/provider"
)

type eventReader struct {
	reader  *bufio.Reader
	skipLF  bool
	started bool
}

func (r *eventReader) next() ([]byte, error) {
	if !r.started {
		r.started = true
		if prefix, _ := r.reader.Peek(3); bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
			_, _ = r.reader.Discard(3)
		}
	}
	var event, line []byte
	dataPresent := false
	for {
		b, err := r.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if r.skipLF {
			r.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if b != '\n' && b != '\r' {
			line = append(line, b)
			continue
		}
		if b == '\r' {
			r.skipLF = true
		}
		if len(line) == 0 {
			if dataPresent {
				return bytes.TrimSuffix(event, []byte{'\n'}), nil
			}
		} else if bytes.Equal(line, []byte("data")) || bytes.HasPrefix(line, []byte("data:")) {
			data := line[4:]
			if len(data) > 0 {
				data = data[1:]
				if len(data) > 0 && data[0] == ' ' {
					data = data[1:]
				}
			}
			event = append(event, data...)
			event = append(event, '\n')
			dataPresent = true
		}
		line = line[:0]
	}
}

func consumeStream(ctx context.Context, body io.ReadCloser, parts chan<- provider.StreamPart, includeRaw bool) {
	defer close(parts)
	var closeOnce sync.Once
	closeBody := func() { closeOnce.Do(func() { _ = body.Close() }) }
	stop := context.AfterFunc(ctx, closeBody)
	defer stop()
	defer closeBody()
	reader := eventReader{reader: bufio.NewReader(body)}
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
		data, err := reader.next()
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
