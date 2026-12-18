package sse

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestReader_FramingCorpus(t *testing.T) {
	cases := []struct {
		Name, Wire string
		Events     []string
	}{
		{"lf-bom", "\ufeff: keepalive\nid: 1\nretry: nope\nunknown: ignored\n\ndata:{\"text\":\"日本🌷\"}\n\ndata: [DONE]\n\n", []string{"{\"text\":\"日本🌷\"}", "[DONE]"}},
		{"cr", "event: custom\rdata: {\"n\":1}\r\rdata: {\"n\":2}\r\r: trailing\r", []string{"{\"n\":1}", "{\"n\":2}"}},
		{"crlf-multiline", "data: {\r\n: keepalive\r\nretry: 3\r\ndata:\"n\":9007199254740993,\r\ndata: \"s\":\"a\\nb\"}\r\n\r\n", []string{"{\n\"n\":9007199254740993,\n\"s\":\"a\\nb\"}"}},
		{"mixed-terminators", "data: {\"a\":1}\r\n\rdata: {\"a\":2}\n\r\ndata: {\"a\":3}\r\n\n", []string{"{\"a\":1}", "{\"a\":2}", "{\"a\":3}"}},
		{"both-empty-and-bare-data", "event: empty\ndata:\n\ndata\r\rdata\ndata:  {}\ndata:\n\n", []string{"", "", "\n {}\n"}},
		{"empty-fields-with-object", "data\ndata:  {}\ndata:\n\n", []string{"\n {}\n"}},
		{"one-space-only", "data:\t{}\n\ndata:  {}\n\n", []string{"\t{}", " {}"}},
		{"literal-fields", "DATA: wrong\n data: wrong\ndata : wrong\ndata-with-suffix: wrong\n: ignored\nevent: x\nid: y\n\n", []string{}},
		{"only-one-initial-bom", "\ufeff\ufeffdata: {\"n\":1}\n\ndata: {\"a\":\"\ufeff\"}\n\n", []string{"{\"a\":\"\ufeff\"}"}},
		{"legacy-mojibake-bom", "ï»¿data: {}\n\n", []string{}},
		{"terminal-bare-cr", "data: {}\r\r", []string{"{}"}},
		{"eof-in-data-line", "data: {}\n\ndata: {\"finish\":true}", []string{"{}"}},
		{"eof-after-data-line", "data: {}\n\ndata: {\"finish\":true}\n", []string{"{}"}},
		{"eof-after-cr-data-line", "data: {}\n\ndata: {\"finish\":true}\r", []string{"{}"}},
		{"single-terminal-cr", "data: {}\r", []string{}},
		{"eof-after-bare-data-line", "data\n", []string{}},
		{"whitespace-is-not-blank", "data: {}\n \n", []string{}},
		{"comments-only", ": ping\r\n: pong\r", []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			wire := []byte(tc.Wire)
			for split := 0; split <= len(wire); split++ {
				t.Run(fmt.Sprintf("split-%d", split), func(t *testing.T) {
					src := io.MultiReader(bytes.NewReader(wire[:split]), bytes.NewReader(wire[split:]))
					require.Equal(t, tc.Events, collect(t, src))
				})
			}
			t.Run("one-byte-reads", func(t *testing.T) {
				require.Equal(t, tc.Events, collect(t, iotest.OneByteReader(bytes.NewReader(wire))))
			})
		})
	}
}

func TestReader_EventLimit(t *testing.T) {
	for _, tc := range []struct {
		name, wire, want string
		limit            int
		tooLarge         bool
	}{
		{name: "exact ascii", wire: "\ufeffdata: abcd\r\r", want: "abcd", limit: 4},
		{name: "complete oversized", wire: "data: abcde\n\n", limit: 4, tooLarge: true},
		{name: "unterminated data", wire: "data: abcde", limit: 4, tooLarge: true},
		{name: "exact multiline", wire: "data: ab\r\ndata:c\r\n\r\n", want: "ab\nc", limit: 4},
		{name: "count the joining newline", wire: "data: abc\ndata: d\n\n", limit: 4, tooLarge: true},
		{name: "join empty data lines", wire: "data\r\ndata:\r\n\r\n", want: "\n", limit: 1},
		{name: "count a BMP rune once", wire: "data: 日\n\n", want: "日", limit: 1},
		{name: "count supplementary runes twice", wire: "data: 🌷\n\n", limit: 1, tooLarge: true},
		{name: "accept supplementary runes at the limit", wire: "data: 🌷\n\n", want: "🌷", limit: 2},
		{name: "preserve invalid UTF-8", wire: "data: \xef\x80!\n\n", want: "\xef\x80!", limit: 3},
		{name: "discard ignored lines within budget", wire: ": hi\n: hi\ndata: data\n\n", want: "data", limit: 4},
		{name: "pending comment shares data budget", wire: "data: abc\n: word", limit: 8, tooLarge: true},
		{name: "oversized ignored line", wire: "id: ignored\n\n", limit: 4, tooLarge: true},
		{name: "short oversized comment", wire: ":1", limit: 1, tooLarge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, src := range []io.Reader{
				strings.NewReader(tc.wire),
				iotest.OneByteReader(strings.NewReader(tc.wire)),
			} {
				reader := NewBoundedReader(src, tc.limit)
				got, err := reader.Next()
				if tc.tooLarge {
					require.ErrorIs(t, err, ErrEventTooLarge)
					require.Nil(t, got)
				} else {
					require.NoError(t, err)
					require.Equal(t, tc.want, string(got))
				}
			}
		})
	}
}

func TestReader_EventLimitStopsReading(t *testing.T) {
	const limit = 8
	const wire = "data: 123456789" + " unread data\n\ndata: later\n\n"
	src := strings.NewReader(wire)
	reader := NewBoundedReader(iotest.OneByteReader(src), limit)
	for range 2 {
		data, err := reader.Next()
		require.ErrorIs(t, err, ErrEventTooLarge)
		require.Nil(t, data)
		require.Equal(t, len(" unread data\n\ndata: later\n\n"), src.Len())
	}
}

func TestReader_EventLimitStopsBeforeCompletingUTF8(t *testing.T) {
	const unread = "\xa2 trailing bytes"
	src := strings.NewReader("data: x\n\xc2" + unread)
	reader := NewBoundedReader(iotest.OneByteReader(src), 1)
	data, err := reader.Next()
	require.ErrorIs(t, err, ErrEventTooLarge)
	require.Nil(t, data)
	require.Equal(t, len(unread), src.Len())
}

func TestReader_EventLimitTakesPrecedenceOverTransportError(t *testing.T) {
	src := io.MultiReader(strings.NewReader("data: x\nd"), iotest.ErrReader(io.ErrUnexpectedEOF))
	reader := NewBoundedReader(iotest.OneByteReader(src), 1)
	data, err := reader.Next()
	require.ErrorIs(t, err, ErrEventTooLarge)
	require.Nil(t, data)
}

func TestReader_TransportError(t *testing.T) {
	cause := errors.New("connection closed unexpectedly")
	src := io.MultiReader(bytes.NewBufferString("data: first\r\rdata: partial"), iotest.ErrReader(cause))
	reader := NewReader(src)
	got, err := reader.Next()
	require.NoError(t, err)
	require.Equal(t, "first", string(got))
	got, err = reader.Next()
	require.ErrorIs(t, err, cause)
	require.Nil(t, got)
}

func TestReader_InitialTransportError(t *testing.T) {
	src := strings.NewReader("d")
	reader := NewReader(iotest.DataErrReader(src))
	data, err := reader.Next()
	require.Nil(t, data)
	require.ErrorIs(t, err, io.EOF)

	reader = NewReader(iotest.TimeoutReader(strings.NewReader("d")))
	data, err = reader.Next()
	require.Nil(t, data)
	require.ErrorIs(t, err, iotest.ErrTimeout)
}

func TestReader_NamedEventLimitTakesPrecedenceOverTransportError(t *testing.T) {
	src := io.MultiReader(strings.NewReader("data: x\nd"), iotest.ErrReader(io.ErrUnexpectedEOF))
	reader := NewBoundedReader(iotest.OneByteReader(src), 1)
	event, err := reader.NextEvent()
	require.ErrorIs(t, err, ErrEventTooLarge)
	require.Zero(t, event)
}

func TestReader_NamedEvents(t *testing.T) {
	const wire = "event: first\revent: second\r\ndata: a\rdata: b\r\r" +
		"event: no-data\n\nevent: empty\ndata:\n\n" +
		"event: reset\nevent\ndata: c\n\ndata: d\n\nevent: unfinished\n"
	reader := NewBoundedReader(iotest.OneByteReader(strings.NewReader(wire)), 32)
	for _, want := range []Event{
		{Type: "second", Data: []byte("a\nb")},
		{Type: "no-data"},
		{Type: "empty", Data: []byte{}},
		{Data: []byte("c")},
		{Data: []byte("d")},
	} {
		event, err := reader.NextEvent()
		require.NoError(t, err)
		require.Equal(t, want, event)
	}
	_, err := reader.NextEvent()
	require.ErrorIs(t, err, io.EOF)
}

func TestReader_NamedEventLimits(t *testing.T) {
	for _, tc := range []struct {
		name, wire string
		limit      int
		want       Event
		tooLarge   bool
	}{
		{name: "combined size", wire: "event: 🌷\ndata: a\n\n", limit: 3, want: Event{Type: "🌷", Data: []byte("a")}},
		{name: "name and data overflow", wire: "event: 🌷\ndata: ab\n\n", limit: 3, tooLarge: true},
		{name: "name overflow after data", wire: "data: a\nevent: 🌷\n\n", limit: 2, tooLarge: true},
		{name: "unfinished name overflow", wire: "event: abcd", limit: 3, tooLarge: true},
		{name: "replaced exact-limit name releases its budget", wire: "event: abcd\nevent: b\ndata: abc\n\n", limit: 4, want: Event{Type: "b", Data: []byte("abc")}},
		{name: "bare reset releases exact-limit name", wire: "event: abcd\nevent\ndata: abcd\n\n", limit: 4, want: Event{Data: []byte("abcd")}},
		{name: "unknown line still shares the budget", wire: "event: abcd\neventually: ignored\n\n", limit: 4, tooLarge: true},
		{name: "empty first data does not exceed a full name budget", wire: "event: abcd\ndata:\n\n", limit: 4, want: Event{Type: "abcd", Data: []byte{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := NewBoundedReader(iotest.OneByteReader(strings.NewReader(tc.wire)), tc.limit)
			got, err := reader.NextEvent()
			if tc.tooLarge {
				require.ErrorIs(t, err, ErrEventTooLarge)
				require.Zero(t, got)
				_, err := reader.Next()
				require.ErrorIs(t, err, ErrEventTooLarge)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func collect(t *testing.T, src io.Reader) []string {
	t.Helper()
	data := []string{}
	reader := NewReader(src)
	for {
		value, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return data
		}
		require.NoError(t, err)
		data = append(data, string(value))
	}
}
