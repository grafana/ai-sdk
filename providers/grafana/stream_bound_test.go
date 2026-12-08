package grafana

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type repeatedEventByte byte

func (b repeatedEventByte) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

type countedEventReader struct {
	io.Reader
	bytes int
}

func (r *countedEventReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.bytes += n
	return n, err
}

func TestModel_StreamEventBackstop(t *testing.T) {
	const bound = 64 * 1024 * 1024
	start := sseFrame(`{"type":"text-start","id":"a"}`)
	for _, terminated := range []bool{false, true} {
		t.Run(map[bool]string{false: "unterminated", true: "complete"}[terminated], func(t *testing.T) {
			tail := ""
			if terminated {
				tail = "\n\n" + sseFrame(finishEvent)
			}
			reader := &countedEventReader{Reader: io.MultiReader(
				strings.NewReader(start+"data: "),
				io.LimitReader(repeatedEventByte('x'), bound+1),
				strings.NewReader(tail),
			)}
			body := &atomicBody{ReadCloser: io.NopCloser(reader)}
			result, err := streamFromBody(t, body).DoStream(context.Background(), provider.CallOptions{})
			require.NoError(t, err)
			parts := collectPartsWithin(t, result, time.Minute)
			require.Len(t, parts, 2)
			assert.Equal(t, provider.PartTextStart, parts[0].Type)
			assert.Equal(t, provider.PartError, parts[1].Type)
			require.NotNil(t, parts[1].APICallError)
			assert.False(t, parts[1].APICallError.IsRetryable)
			assert.Equal(t, 200, parts[1].APICallError.StatusCode)
			assert.ErrorIs(t, parts[1].APICallError, errStreamEventTooLarge)
			assert.Equal(t, "grafana: stream event exceeds size limit", parts[1].APICallError.Message)
			assert.Equal(t, int32(1), body.closed.Load())
			assert.LessOrEqual(t, reader.bytes, len(start)+6+bound+4096)
		})
	}
}

func TestEventReader_Boundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		limit   int
		want    string
		wantErr error
	}{
		{"exact data", "data: abcdef\n\n", 6, "abcdef", nil},
		{"one over", "data: abcdefg\n\n", 6, "", errStreamEventTooLarge},
		{"unterminated exact", "data: abcdef", 6, "", io.EOF},
		{"unterminated over", "data: abcdefg", 6, "", errStreamEventTooLarge},
		{"multiline exact", "data: abc\ndata:def\n\n", 7, "abc\ndef", nil},
		{"multiline over", "data: abc\ndata:defg\n\n", 7, "", errStreamEventTooLarge},
		{"empty line separator exact", "data: abc\ndata\n\n", 4, "abc\n", nil},
		{"empty line separator over", "data: abc\ndata\n\n", 3, "", errStreamEventTooLarge},
		{"BMP exact", "data: é界\n\n", 2, "é界", nil},
		{"BMP over", "data: é界a\n\n", 2, "", errStreamEventTooLarge},
		{"supplementary exact", "data: 😀😀\n\n", 4, "😀😀", nil},
		{"supplementary over", "data: 😀😀a\n\n", 4, "", errStreamEventTooLarge},
		{"supplementary crosses", "data: a😀\n\n", 2, "", errStreamEventTooLarge},
		{"comment exact", ":12345\ndata: x\n\n", 6, "x", nil},
		{"comment over", ":123456", 6, "", errStreamEventTooLarge},
		{"field over", "unknown:123456", 6, "", errStreamEventTooLarge},
		{"data plus comment exact", "data: abc\n:123\n\n", 7, "abc", nil},
		{"data plus comment over", "data: abc\n:1234", 7, "", errStreamEventTooLarge},
		{"data plus bare nondata prefix", "data: abc\ndat\n\n", 5, "", errStreamEventTooLarge},
		{"CRLF framing", "data: abc\r\ndata: def\r\n\r\n", 7, "abc\ndef", nil},
		{"CR framing", "data: abc\rdata: def\r\r", 7, "abc\ndef", nil},
		{"initial BOM", "\xef\xbb\xbfdata: abc\n\n", 3, "abc", nil},
		{"malformed UTF-8 preserved", "data: \xff\xfe\n\n", 2, "\xff\xfe", nil},
		{"malformed UTF-8 over", "data: \xff\xfea\n\n", 2, "", errStreamEventTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, fragmented := range []bool{false, true} {
				var input io.Reader = strings.NewReader(tc.input)
				if fragmented {
					input = iotest.OneByteReader(input)
				}
				reader := eventReader{reader: bufio.NewReader(input), maxEventSize: tc.limit}
				got, err := reader.next()
				require.ErrorIs(t, err, tc.wantErr)
				assert.Equal(t, tc.want, string(got))
			}
		})
	}
}

func TestEventReader_FixedProductionBoundary(t *testing.T) {
	const bound = 64 * 1024 * 1024
	for _, extra := range []int{0, 1} {
		reader := eventReader{reader: bufio.NewReader(io.MultiReader(
			strings.NewReader("data: "),
			io.LimitReader(repeatedEventByte('x'), int64(bound+extra)),
			strings.NewReader("\n\ndata: next\n\n"),
		))}
		got, err := reader.next()
		if extra != 0 {
			require.ErrorIs(t, err, errStreamEventTooLarge)
			assert.Empty(t, got)
			continue
		}
		require.NoError(t, err)
		assert.Len(t, got, bound)
		got, err = reader.next()
		require.NoError(t, err)
		assert.Equal(t, "next", string(got))
	}
}

func BenchmarkEventReader64MiB(b *testing.B) {
	const bound = 64 * 1024 * 1024
	b.ReportAllocs()
	b.SetBytes(bound)
	for range b.N {
		reader := eventReader{reader: bufio.NewReader(io.MultiReader(
			strings.NewReader("data: "),
			io.LimitReader(repeatedEventByte('x'), bound),
			strings.NewReader("\n\n"),
		))}
		data, err := reader.next()
		require.NoError(b, err)
		require.Len(b, data, bound)
	}
}
