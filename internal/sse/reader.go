package sse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math"
	"unicode/utf8"
)

// DefaultMaxEventSize is the upstream event budget in UTF-16 code units.
const DefaultMaxEventSize = 64 * 1024 * 1024

// ErrEventTooLarge reports that the event or its pending line exceeded the budget.
var ErrEventTooLarge = errors.New("sse: event exceeds size limit")

// Event is a framed SSE message. Data is nil if the event had no data field.
type Event struct {
	Type string
	Data []byte
}

// Reader frames an SSE stream without interpreting the payload.
type Reader struct {
	src          *bufio.Reader
	maxEventSize int
	skipLF       bool
	started      bool
	exceeded     bool
}

// NewReader frames an SSE stream, preserving payload bytes for caller validation.
func NewReader(src io.Reader) *Reader {
	return &Reader{src: bufio.NewReader(src)}
}

// NewBoundedReader frames an SSE stream with a per-event budget in UTF-16 code units.
// A nonpositive maxEventSize selects DefaultMaxEventSize.
func NewBoundedReader(src io.Reader, maxEventSize int) *Reader {
	if maxEventSize <= 0 {
		maxEventSize = DefaultMaxEventSize
	}
	return &Reader{src: bufio.NewReader(src), maxEventSize: maxEventSize}
}

// Next returns one blank-line-delimited data event, including empty data.
// At EOF, any unfinished event is discarded. ErrEventTooLarge is terminal.
func (r *Reader) Next() ([]byte, error) {
	event, err := r.readEvent(false)
	return event.Data, err
}

// NextEvent returns one named or data-bearing event, preserving its event type.
// At EOF, any unfinished event is discarded. ErrEventTooLarge is terminal.
func (r *Reader) NextEvent() (Event, error) {
	return r.readEvent(true)
}

func (r *Reader) readEvent(named bool) (Event, error) {
	if r.exceeded {
		return Event{}, ErrEventTooLarge
	}
	event, err := r.next(named)
	r.exceeded = err == ErrEventTooLarge
	return event, err
}

type lineField uint8

const (
	fieldPrefix lineField = iota
	fieldValueStart
	fieldValue
	fieldIgnored
)

const (
	dataField  = "data:"
	eventField = "event:"
)

func (r *Reader) next(named bool) (Event, error) {
	if !r.started {
		r.started = true
		prefix, err := r.src.Peek(3)
		if err != nil && err != io.EOF {
			return Event{}, err
		}
		if bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
			_, _ = r.src.Discard(3)
		}
	}
	event := eventData{limit: r.maxEventSize}
	field, prefix, lineUnits := fieldPrefix, dataField, 0
	for {
		b, err := r.src.ReadByte()
		if err != nil {
			if err == io.EOF && field == fieldPrefix && !event.fits(lineUnits) {
				return Event{}, ErrEventTooLarge
			}
			return Event{}, err
		}
		if r.skipLF {
			r.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if b == '\r' || b == '\n' {
			r.skipLF = b == '\r'
			if lineUnits == 0 && (event.data != nil || len(event.name) != 0) {
				return Event{Type: string(event.name), Data: event.data}, nil
			}
			if field == fieldPrefix {
				if lineUnits == len(prefix)-1 {
					if !event.beginLine(prefix) {
						return Event{}, ErrEventTooLarge
					}
				} else if !event.fits(lineUnits) {
					return Event{}, ErrEventTooLarge
				}
			}
			field, prefix, lineUnits = fieldPrefix, dataField, 0
			continue
		}

		c, size := rune(b), 1
		if b >= utf8.RuneSelf {
			pendingUnits := 0
			if field == fieldPrefix || field == fieldIgnored {
				pendingUnits = lineUnits
			}
			if !event.fits(pendingUnits + 1) {
				return Event{}, ErrEventTooLarge
			}
			_ = r.src.UnreadByte()
			c, size, err = r.src.ReadRune()
			if err != nil {
				return Event{}, err
			}
		}

		switch field {
		case fieldPrefix:
			if named && lineUnits == 0 && c == 'e' {
				prefix = eventField
			}
			if prefix == dataField && (!named || event.data != nil) && !event.fits(1) {
				return Event{}, ErrEventTooLarge
			}
			if c == rune(prefix[lineUnits]) {
				lineUnits++
				if lineUnits == len(prefix) {
					if !event.beginLine(prefix) {
						return Event{}, ErrEventTooLarge
					}
					field = fieldValueStart
				}
				continue
			}
			field = fieldIgnored
			fallthrough
		case fieldIgnored:
			lineUnits += utf16Units(c)
			if !event.fits(lineUnits) {
				return Event{}, ErrEventTooLarge
			}
		case fieldValueStart:
			field = fieldValue
			if c == ' ' {
				continue
			}
			fallthrough
		case fieldValue:
			if !event.appendRune(prefix, c, b, size) {
				return Event{}, ErrEventTooLarge
			}
		}
	}
}

func utf16Units(c rune) int {
	if c > 0xffff {
		return 2
	}
	return 1
}

type eventData struct {
	data      []byte
	name      []byte
	nameUnits int
	units     int
	limit     int
}

func (e *eventData) fits(extra int) bool {
	return e.limit == 0 || extra <= e.limit-e.units
}

func (e *eventData) beginLine(prefix string) bool {
	if prefix == eventField {
		e.units -= e.nameUnits
		e.name, e.nameUnits = nil, 0
		return true
	}
	if e.data != nil {
		return e.appendRune(dataField, '\n', '\n', 1)
	}
	e.data = []byte{}
	return true
}

func (e *eventData) appendRune(prefix string, c rune, original byte, size int) bool {
	units := utf16Units(c)
	if !e.fits(units) {
		return false
	}
	e.units += units
	if prefix == eventField {
		e.nameUnits += units
		e.name = appendEventRune(e.name, c, original, size, e.limit)
	} else {
		e.data = appendEventRune(e.data, c, original, size, e.limit)
	}
	return true
}

func appendEventRune(dst []byte, c rune, original byte, size, limit int) []byte {
	const maxBytesPerUnit = 3
	if limit > 0 && limit <= math.MaxInt/maxBytesPerUnit && len(dst)+size > cap(dst) {
		capacity := min(max(64, len(dst)+size, 2*cap(dst)), maxBytesPerUnit*limit)
		grown := make([]byte, len(dst), capacity)
		copy(grown, dst)
		dst = grown
	}
	if size == 1 {
		return append(dst, original)
	}
	return utf8.AppendRune(dst, c)
}
