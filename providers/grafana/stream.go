package grafana

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/provider"
)

const maxStreamEventSize = 64 * 1024 * 1024

var errStreamEventTooLarge = errors.New("grafana: stream event exceeds size limit")

type eventReader struct {
	reader       *bufio.Reader
	skipLF       bool
	started      bool
	maxEventSize int
}

func (r *eventReader) next() ([]byte, error) {
	if !r.started {
		r.started = true
		if prefix, _ := r.reader.Peek(3); bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
			_, _ = r.reader.Discard(3)
		}
	}
	limit := r.maxEventSize
	if limit == 0 {
		limit = maxStreamEventSize
	}
	var event []byte
	eventUnits, lineUnits, prefixLen := 0, 0, 0
	dataPresent, dataLine, ignoredLine, skipSpace := false, false, false, false
	growEvent := func(extra int) {
		if len(event)+extra <= cap(event) {
			return
		}
		capacity := min(max(64, 2*cap(event)), 3*limit)
		grown := make([]byte, len(event), capacity)
		copy(grown, event)
		event = grown
	}
	beginData := func() error {
		if dataPresent {
			if eventUnits == limit {
				return errStreamEventTooLarge
			}
			growEvent(1)
			event = append(event, '\n')
			eventUnits++
		}
		dataPresent = true
		return nil
	}
	for {
		b, err := r.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		c, size := rune(b), 1
		if b >= utf8.RuneSelf {
			_ = r.reader.UnreadByte()
			c, size, err = r.reader.ReadRune()
			if err != nil {
				return nil, err
			}
		}
		if r.skipLF {
			r.skipLF = false
			if c == '\n' {
				continue
			}
		}
		if c == '\n' || c == '\r' {
			r.skipLF = c == '\r'
			if lineUnits == 0 && dataPresent {
				return event, nil
			}
			if !ignoredLine && !dataLine && prefixLen == len("data") {
				if err := beginData(); err != nil {
					return nil, err
				}
			} else if !dataLine && eventUnits+lineUnits > limit {
				return nil, errStreamEventTooLarge
			}
			lineUnits, prefixLen = 0, 0
			dataLine, ignoredLine, skipSpace = false, false, false
			continue
		}
		units := 1
		if c > 0xffff {
			units = 2
		}
		lineUnits += units
		if dataLine {
			if skipSpace {
				skipSpace = false
				if c == ' ' {
					continue
				}
			}
			if eventUnits+units > limit {
				return nil, errStreamEventTooLarge
			}
			growEvent(size)
			if size == 1 {
				event = append(event, b)
			} else {
				event = utf8.AppendRune(event, c)
			}
			eventUnits += units
		} else if !ignoredLine && c == rune("data:"[prefixLen]) {
			prefixLen++
			if prefixLen == len("data:") {
				if err := beginData(); err != nil {
					return nil, err
				}
				dataLine, skipSpace = true, true
			}
		} else {
			ignoredLine = true
			if eventUnits+lineUnits > limit {
				return nil, errStreamEventTooLarge
			}
		}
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
		if errors.Is(err, errStreamEventTooLarge) {
			send(provider.StreamPart{Type: provider.PartError, APICallError: protocolError("grafana: stream event exceeds size limit", 200, err)})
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
