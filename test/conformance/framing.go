//go:build conformance

package conformance

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
)

// Framing prepares a JSON-lines fixture to be served in a provider's wire format.
type Framing interface {
	ContentType() string
	PrepareFixture(fixture []byte) (func(http.ResponseWriter), error)
}

// SSEFraming wraps each fixture line in an SSE event.
type SSEFraming struct{}

func (SSEFraming) ContentType() string { return "text/event-stream" }

func (SSEFraming) PrepareFixture(fixture []byte) (func(http.ResponseWriter), error) {
	return func(w http.ResponseWriter) {
		flusher, _ := w.(http.Flusher)
		scanner := bufio.NewScanner(bytes.NewReader(fixture))
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				continue
			}
			eventType := extractSSEEventType(line)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, line)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}, nil
}

type rawSSEFraming struct{ SSEFraming }

func (rawSSEFraming) PrepareFixture(fixture []byte) (func(http.ResponseWriter), error) {
	return func(w http.ResponseWriter) { _, _ = w.Write(fixture) }, nil
}

func extractSSEEventType(line string) string {
	var m struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(line), &m); err != nil || m.Type == "" {
		return "unknown"
	}
	return m.Type
}

// BedrockFraming encodes one Smithy EventStream frame per fixture event.
type BedrockFraming struct{}

func (BedrockFraming) ContentType() string { return "application/vnd.amazon.eventstream" }

func (BedrockFraming) PrepareFixture(fixture []byte) (func(http.ResponseWriter), error) {
	var frames [][]byte
	encoder := eventstream.NewEncoder()
	scanner := bufio.NewScanner(bytes.NewReader(fixture))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		msg, err := bedrockFixtureMessage(scanner.Bytes())
		if err != nil {
			return nil, fmt.Errorf("%d: %w", line, err)
		}
		var frame bytes.Buffer
		if err := encoder.Encode(&frame, msg); err != nil {
			return nil, fmt.Errorf("%d: encoding event-stream frame: %w", line, err)
		}
		frames = append(frames, frame.Bytes())
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%d: reading event-stream fixture: %w", line+1, err)
	}
	if len(frames) == 0 {
		return nil, fmt.Errorf("1: empty event-stream fixture")
	}
	return func(w http.ResponseWriter) {
		flusher, _ := w.(http.Flusher)
		for _, frame := range frames {
			if _, err := w.Write(frame); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}, nil
}

func bedrockFixtureMessage(line []byte) (eventstream.Message, error) {
	if !utf8.Valid(line) || !json.Valid(line) {
		return eventstream.Message{}, fmt.Errorf("invalid UTF-8 or JSON in event-stream fixture")
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') || !dec.More() {
		return eventstream.Message{}, fmt.Errorf("expected an object with one event type")
	}
	keyStart := dec.InputOffset()
	if _, err := dec.Token(); err != nil {
		return eventstream.Message{}, fmt.Errorf("reading event type: %w", err)
	}
	key := bytes.TrimSpace(line[keyStart:dec.InputOffset()])
	eventType, err := jsontext.AppendUnquote(nil, key)
	if err != nil || len(eventType) == 0 {
		return eventstream.Message{}, fmt.Errorf("expected a nonempty, well-formed event type")
	}
	var payload json.RawMessage
	if err := dec.Decode(&payload); err != nil {
		return eventstream.Message{}, fmt.Errorf("decoding event payload: %w", err)
	}
	if dec.More() || len(payload) == 0 || payload[0] != '{' {
		return eventstream.Message{}, fmt.Errorf("expected one event type with a JSON object payload")
	}
	return eventstream.Message{
		Headers: eventstream.Headers{
			{Name: ":message-type", Value: eventstream.StringValue("event")},
			{Name: ":event-type", Value: eventstream.StringValue(eventType)},
			{Name: ":content-type", Value: eventstream.StringValue("application/json")},
		},
		Payload: payload,
	}, nil
}
