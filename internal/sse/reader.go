package sse

import (
	"bufio"
	"bytes"
	"io"
)

// Reader extracts data from an SSE stream without interpreting the payload.
type Reader struct {
	src     *bufio.Reader
	skipLF  bool
	started bool
}

// NewReader frames an SSE stream, preserving payload bytes for caller validation.
func NewReader(src io.Reader) *Reader {
	return &Reader{src: bufio.NewReader(src)}
}

// Next returns one blank-line-delimited data event, including empty data.
// At EOF, any unfinished event is discarded.
func (r *Reader) Next() ([]byte, error) {
	if !r.started {
		r.started = true
		prefix, err := r.src.Peek(3)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
			_, _ = r.src.Discard(3)
		}
	}
	var data, line []byte
	for {
		b, err := r.src.ReadByte()
		if err != nil {
			return nil, err
		}
		if r.skipLF {
			r.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if b != '\r' && b != '\n' {
			line = append(line, b)
			continue
		}
		r.skipLF = b == '\r'
		switch {
		case len(line) == 0:
			if len(data) > 0 {
				return data[:len(data)-1], nil
			}
		case bytes.Equal(line, []byte("data")):
			data = append(data, '\n')
		case bytes.HasPrefix(line, []byte("data:")):
			data = append(data, bytes.TrimPrefix(line[5:], []byte(" "))...)
			data = append(data, '\n')
		}
		line = line[:0]
	}
}
