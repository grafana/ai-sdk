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

// Reader extracts data from an SSE stream without interpreting the payload.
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
	if r.exceeded {
		return nil, ErrEventTooLarge
	}
	data, err := r.next()
	r.exceeded = err == ErrEventTooLarge
	return data, err
}

type lineField uint8

const (
	fieldPrefix lineField = iota
	fieldDataStart
	fieldData
	fieldIgnored
)

const dataField = "data:"

func (r *Reader) next() ([]byte, error) {
	if !r.started {
		r.started = true
		prefix, err := r.src.Peek(3)
		if err != nil && err != io.EOF {
			return nil, err
		}
		if bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
			_, _ = r.src.Discard(3)
		}
	}
	event := eventData{data: []byte{}, limit: r.maxEventSize}
	field, lineUnits := fieldPrefix, 0
	for {
		b, err := r.src.ReadByte()
		if err != nil {
			if err == io.EOF && field == fieldPrefix && !event.fits(lineUnits) {
				return nil, ErrEventTooLarge
			}
			return nil, err
		}
		if r.skipLF {
			r.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if b == '\r' || b == '\n' {
			r.skipLF = b == '\r'
			if lineUnits == 0 && event.present {
				return event.data, nil
			}
			if field == fieldPrefix {
				if lineUnits == len(dataField)-1 {
					if !event.beginLine() {
						return nil, ErrEventTooLarge
					}
				} else if !event.fits(lineUnits) {
					return nil, ErrEventTooLarge
				}
			}
			field, lineUnits = fieldPrefix, 0
			continue
		}

		c, size := rune(b), 1
		if b >= utf8.RuneSelf {
			pendingUnits := 0
			if field == fieldPrefix || field == fieldIgnored {
				pendingUnits = lineUnits
			}
			if !event.fits(pendingUnits + 1) {
				return nil, ErrEventTooLarge
			}
			_ = r.src.UnreadByte()
			c, size, err = r.src.ReadRune()
			if err != nil {
				return nil, err
			}
		}

		switch field {
		case fieldPrefix:
			if !event.fits(1) {
				return nil, ErrEventTooLarge
			}
			if c == rune(dataField[lineUnits]) {
				lineUnits++
				if lineUnits == len(dataField) {
					if !event.beginLine() {
						return nil, ErrEventTooLarge
					}
					field = fieldDataStart
				}
				continue
			}
			field = fieldIgnored
			fallthrough
		case fieldIgnored:
			lineUnits += utf16Units(c)
			if !event.fits(lineUnits) {
				return nil, ErrEventTooLarge
			}
		case fieldDataStart:
			field = fieldData
			if c == ' ' {
				continue
			}
			fallthrough
		case fieldData:
			if !event.appendRune(c, b, size) {
				return nil, ErrEventTooLarge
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
	data    []byte
	units   int
	limit   int
	present bool
}

func (e *eventData) fits(extra int) bool {
	return e.limit == 0 || extra <= e.limit-e.units
}

func (e *eventData) beginLine() bool {
	if e.present {
		return e.appendRune('\n', '\n', 1)
	}
	e.present = true
	return true
}

func (e *eventData) appendRune(c rune, original byte, size int) bool {
	units := utf16Units(c)
	if !e.fits(units) {
		return false
	}
	const maxBytesPerUnit = 3
	if e.limit > 0 && e.limit <= math.MaxInt/maxBytesPerUnit && len(e.data)+size > cap(e.data) {
		capacity := min(max(64, len(e.data)+size, 2*cap(e.data)), maxBytesPerUnit*e.limit)
		grown := make([]byte, len(e.data), capacity)
		copy(grown, e.data)
		e.data = grown
	}
	if size == 1 {
		e.data = append(e.data, original)
	} else {
		e.data = utf8.AppendRune(e.data, c)
	}
	e.units += units
	return true
}
