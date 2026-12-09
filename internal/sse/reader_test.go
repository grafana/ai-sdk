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
