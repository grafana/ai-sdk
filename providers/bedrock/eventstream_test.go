package bedrock

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeFrame_RoundTrip(t *testing.T) {
	hdr := frameHeader{
		MessageType: "event",
		EventType:   "contentBlockDelta",
		ContentType: "application/json",
	}
	payload := []byte(`{"contentBlockIndex":0,"delta":{"text":"hi"}}`)
	frame := encodeFrame(hdr, payload)

	var got []frameHeader
	var payloads [][]byte
	err := decodeEventStream(bytes.NewReader(frame), func(h frameHeader, p []byte) error {
		got = append(got, h)
		payloads = append(payloads, p)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "event", got[0].MessageType)
	assert.Equal(t, "contentBlockDelta", got[0].EventType)
	assert.Equal(t, "application/json", got[0].ContentType)
	assert.Equal(t, payload, payloads[0])
}

func TestEncodeFrame_MultipleFramesSerial(t *testing.T) {
	var buf bytes.Buffer
	for i, msg := range []string{"first", "second", "third"} {
		hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
		buf.Write(encodeFrame(hdr, []byte(msg)))
		_ = i
	}
	var got []string
	err := decodeEventStream(&buf, func(_ frameHeader, p []byte) error {
		got = append(got, string(p))
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"first", "second", "third"}, got)
}

func TestEncodeFrame_PartialReads(t *testing.T) {
	// Build several frames, then feed them through a reader that returns one
	// byte at a time to exercise the buffering path.
	var buf bytes.Buffer
	for _, msg := range []string{"a", "bb", "ccc"} {
		hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
		buf.Write(encodeFrame(hdr, []byte(msg)))
	}
	src := &slowReader{buf: buf.Bytes()}
	var got []string
	err := decodeEventStream(src, func(_ frameHeader, p []byte) error {
		got = append(got, string(p))
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "bb", "ccc"}, got)
}

func TestEncodeFrame_ExceptionEvent(t *testing.T) {
	hdr := frameHeader{
		MessageType:   "exception",
		ExceptionType: "throttlingException",
		ContentType:   "application/json",
	}
	payload := []byte(`{"message":"rate limit"}`)
	frame := encodeFrame(hdr, payload)

	err := decodeEventStream(bytes.NewReader(frame), func(h frameHeader, p []byte) error {
		assert.Equal(t, "exception", h.MessageType)
		assert.Equal(t, "throttlingException", h.ExceptionType)
		assert.Equal(t, payload, p)
		return nil
	})
	require.NoError(t, err)
}

func TestEncodeFrame_TruncatedFrameReturnsUnexpectedEOF(t *testing.T) {
	hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
	frame := encodeFrame(hdr, []byte("hi"))
	truncated := frame[:len(frame)-5]
	err := decodeEventStream(bytes.NewReader(truncated), func(_ frameHeader, _ []byte) error {
		return nil
	})
	require.Error(t, err)
	assert.Equal(t, io.ErrUnexpectedEOF, err)
}

func TestEncodeFrame_BadPreludeCRC(t *testing.T) {
	hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
	frame := encodeFrame(hdr, []byte("hi"))
	// Corrupt the prelude CRC (bytes 8-11) so the decoder rejects the frame.
	binary.BigEndian.PutUint32(frame[8:12], 0xdeadbeef)
	err := decodeEventStream(bytes.NewReader(frame), func(_ frameHeader, _ []byte) error {
		return nil
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrCRCMismatch), "got: %v", err)
}

func TestEncodeFrame_BadMessageCRC(t *testing.T) {
	hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
	frame := encodeFrame(hdr, []byte("hi"))
	// Corrupt the payload so the message CRC fails.
	frame[len(frame)-7] ^= 0xff
	err := decodeEventStream(bytes.NewReader(frame), func(_ frameHeader, _ []byte) error {
		return nil
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrCRCMismatch), "got: %v", err)
}

func TestEncodeFrame_OtherHeaders(t *testing.T) {
	hdr := frameHeader{
		MessageType: "event",
		EventType:   "contentBlockDelta",
		Other:       map[string]string{"x-custom": "value"},
	}
	frame := encodeFrame(hdr, []byte("{}"))
	err := decodeEventStream(bytes.NewReader(frame), func(h frameHeader, _ []byte) error {
		assert.Equal(t, "value", h.Other["x-custom"])
		return nil
	})
	require.NoError(t, err)
}

func TestEncodeFrame_CallbackErrorStopsDecoding(t *testing.T) {
	var buf bytes.Buffer
	for i := 0; i < 3; i++ {
		hdr := frameHeader{MessageType: "event", EventType: "contentBlockDelta"}
		buf.Write(encodeFrame(hdr, []byte("x")))
	}
	want := errors.New("stop")
	count := 0
	err := decodeEventStream(&buf, func(_ frameHeader, _ []byte) error {
		count++
		if count == 2 {
			return want
		}
		return nil
	})
	assert.Equal(t, want, err)
	assert.Equal(t, 2, count)
}

// slowReader returns one byte per Read call. Used to ensure the decoder
// buffers across partial reads correctly.
type slowReader struct {
	buf []byte
	off int
}

func (s *slowReader) Read(p []byte) (int, error) {
	if s.off >= len(s.buf) {
		return 0, io.EOF
	}
	p[0] = s.buf[s.off]
	s.off++
	return 1, nil
}

func TestParseHeaders_KnownTypes(t *testing.T) {
	// Construct a raw header block with various value types.
	var buf bytes.Buffer
	writeHeader := func(name string, valueType byte, value []byte) {
		buf.WriteByte(byte(len(name)))
		buf.WriteString(name)
		buf.WriteByte(valueType)
		buf.Write(value)
	}
	writeString := func(name, value string) {
		l := make([]byte, 2)
		binary.BigEndian.PutUint16(l, uint16(len(value)))
		writeHeader(name, 7, append(l, []byte(value)...))
	}
	writeString(":event-type", "messageStart")
	writeString(":content-type", "application/json")
	writeHeader("intval", 4, []byte{0, 0, 0, 7}) // int32 skipped
	writeString(":message-type", "event")

	hdr, err := parseHeaders(buf.Bytes())
	require.NoError(t, err)
	assert.Equal(t, "messageStart", hdr.EventType)
	assert.Equal(t, "application/json", hdr.ContentType)
	assert.Equal(t, "event", hdr.MessageType)
	assert.NotContains(t, hdr.Other, "intval", "non-string headers are dropped from Other")
}

func TestParseHeaders_TruncatedReturnsError(t *testing.T) {
	_, err := parseHeaders([]byte{0x05, 'a', 'b'})
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "truncated"), "got: %v", err)
}

func TestDecodeEventStream_IndependentFrame(t *testing.T) {
	// Encoded independently with Python struct/zlib.crc32, including an int32 vendor header.
	frame, err := hex.DecodeString("0000007a0000003cf92f5b800d3a6d6573736167652d747970650700056576656e740676656e646f7204000000070b3a6576656e742d7479706507000b6d65737361676553746f707b2273746f70526561736f6e223a22656e645f7475726e222c226e223a393030373139393235343734303939337df42b9115")
	require.NoError(t, err)
	var decoded int
	require.NoError(t, decodeEventStream(&slowReader{buf: frame}, func(h frameHeader, p []byte) error {
		decoded++
		assert.Equal(t, "event", h.MessageType)
		assert.Equal(t, "messageStop", h.EventType)
		assert.NotContains(t, h.Other, "vendor")
		assert.Equal(t, `{"stopReason":"end_turn","n":9007199254740993}`, string(p))
		return nil
	}))
	assert.Equal(t, 1, decoded)
}

func TestDecodeEventStream_FrameLengthBounds(t *testing.T) {
	for _, n := range []uint32{0, minFrameLen - 1, maxFrameLength + 1, ^uint32(0)} {
		var prefix [4]byte
		binary.BigEndian.PutUint32(prefix[:], n)
		err := decodeEventStream(&slowReader{buf: prefix[:]}, func(frameHeader, []byte) error {
			t.Fatal("out-of-bounds frame was delivered")
			return nil
		})
		require.ErrorContains(t, err, "frame length")
		assert.NotErrorIs(t, err, io.ErrUnexpectedEOF)
	}
}

func encodeFrame(hdr frameHeader, payload []byte) []byte {
	headerBytes := encodeHeaders(hdr)
	headersLen := len(headerBytes)
	totalLen := preludeSize + 4 + headersLen + len(payload) + 4

	frame := make([]byte, 0, totalLen)
	prelude := make([]byte, 8)
	binary.BigEndian.PutUint32(prelude[:4], uint32(totalLen))
	binary.BigEndian.PutUint32(prelude[4:], uint32(headersLen))
	frame = append(frame, prelude...)
	preludeCRC := crc32.ChecksumIEEE(prelude)
	preludeCRCBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(preludeCRCBytes, preludeCRC)
	frame = append(frame, preludeCRCBytes...)
	frame = append(frame, headerBytes...)
	frame = append(frame, payload...)
	messageCRC := crc32.ChecksumIEEE(frame)
	messageCRCBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(messageCRCBytes, messageCRC)
	frame = append(frame, messageCRCBytes...)
	return frame
}

func encodeHeaders(hdr frameHeader) []byte {
	var buf []byte
	add := func(name, value string) {
		if name == "" || value == "" {
			return
		}
		buf = append(buf, byte(len(name)))
		buf = append(buf, name...)
		buf = append(buf, 7) // string type
		lenBytes := make([]byte, 2)
		binary.BigEndian.PutUint16(lenBytes, uint16(len(value)))
		buf = append(buf, lenBytes...)
		buf = append(buf, value...)
	}
	// Known headers first for deterministic ordering.
	add(":message-type", hdr.MessageType)
	add(":event-type", hdr.EventType)
	add(":exception-type", hdr.ExceptionType)
	add(":content-type", hdr.ContentType)
	for k, v := range hdr.Other {
		add(k, v)
	}
	return buf
}
