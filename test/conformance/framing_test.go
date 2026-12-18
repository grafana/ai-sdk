//go:build conformance

package conformance

import (
	"encoding/binary"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSEFraming_ContentType(t *testing.T) {
	assert.Equal(t, "text/event-stream", SSEFraming{}.ContentType())
}

func TestBedrockFraming_ContentType(t *testing.T) {
	assert.Equal(t, "application/vnd.amazon.eventstream", BedrockFraming{}.ContentType())
}

func TestBedrockFraming_EncodesValidFrames(t *testing.T) {
	fixture := []byte(`{"messageStart":{"role":"assistant"}}
{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}
`)
	rec := httptest.NewRecorder()
	writeFixtureForTest(t, BedrockFraming{}, rec, fixture)

	body := rec.Body.Bytes()
	require.NotEmpty(t, body)

	// Parse the bytes back: validate prelude + headers + payload for the
	// first frame so we know the encoding is well-formed.
	require.GreaterOrEqual(t, len(body), 16)
	totalLen := binary.BigEndian.Uint32(body[:4])
	headersLen := binary.BigEndian.Uint32(body[4:8])
	preludeCRC := binary.BigEndian.Uint32(body[8:12])
	assert.Equal(t, crc32.ChecksumIEEE(body[:8]), preludeCRC)

	// Extract :event-type from headers by linear scan.
	headers := body[12 : 12+headersLen]
	assert.True(t, strings.Contains(string(headers), "messageStart"))

	// Verify total frame length matches.
	require.GreaterOrEqual(t, len(body), int(totalLen))
	// CRC32 of the full first frame minus the last 4 bytes must equal the
	// trailing 4 bytes.
	firstFrame := body[:totalLen]
	assert.Equal(t, crc32.ChecksumIEEE(firstFrame[:len(firstFrame)-4]),
		binary.BigEndian.Uint32(firstFrame[len(firstFrame)-4:]))
}

func TestSSEFraming_EmitsEventTypeAndData(t *testing.T) {
	fixture := []byte(`{"type":"message_start","data":{"foo":"bar"}}` + "\n")
	rec := httptest.NewRecorder()
	writeFixtureForTest(t, SSEFraming{}, rec, fixture)
	body := rec.Body.String()
	assert.Contains(t, body, "event: message_start")
	assert.Contains(t, body, "data: ")
}

func TestBedrockFraming_RejectsMalformedFixture(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
	}{
		{"truncated JSON", `{"metadata":{`},
		{"unpaired surrogate in event type", `{"\ud800":{}}`},
		{"blank record", "\n{}"},
		{"over-depth payload", `{"metadata":{"n":` + strings.Repeat("[", 9999) + "0" + strings.Repeat("]", 9999) + "}}"},
		{"multiple events", `{"first":{},"second":{}}`},
		{"duplicate event type", `{"first":{},"first":{}}`},
		{"invalid payload type", `{"metadata":null}`},
		{"empty event type", `{"":{}}`},
		{"oversized event type", `{"` + strings.Repeat("x", 32768) + `":{}}`},
		{"oversized line", `{"metadata":{"x":"` + strings.Repeat("x", 1024*1024) + `"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "input-2.chunks.txt")
			valid := []byte("{\"messageStart\":{\"role\":\"assistant\"}}\n")
			require.NoError(t, os.WriteFile(filepath.Join(dir, "input-1.chunks.txt"), valid, 0600))
			require.NoError(t, os.WriteFile(path, append(valid, tc.line...), 0600))
			rs, err := NewReplayServerWithFraming(dir, "bedrock", BedrockFraming{})
			if rs != nil {
				t.Cleanup(rs.Close)
			}
			require.ErrorContains(t, err, path+":2:")
		})
	}
}

func TestBedrockFraming_PayloadPreserved(t *testing.T) {
	// Encode + decode (manual reads from bytes) to assert payload bytes are
	// exactly the inner JSON object.
	fixture := []byte(`{"foo":{"bar" : 9007199254740993}}` + "\n")
	rec := httptest.NewRecorder()
	writeFixtureForTest(t, BedrockFraming{}, rec, fixture)
	body := rec.Body.Bytes()
	totalLen := binary.BigEndian.Uint32(body[:4])
	headersLen := binary.BigEndian.Uint32(body[4:8])
	payload := body[12+headersLen : totalLen-4]
	assert.Equal(t, `{"bar" : 9007199254740993}`, string(payload))
}

func TestBedrockFraming_UnicodeEventType(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{`\ud801\udc00`, "𐐀"},
		{`\ufffd`, "�"},
	} {
		msg, err := bedrockFixtureMessage([]byte(`{"` + tc.key + `":{}}`))
		require.NoError(t, err)
		assert.Equal(t, tc.want, msg.Headers.Get(":event-type").String())
	}
}

func writeFixtureForTest(t *testing.T, framing Framing, w http.ResponseWriter, fixture []byte) {
	t.Helper()
	writeFixture, err := framing.PrepareFixture(fixture)
	require.NoError(t, err)
	writeFixture(w)
}

var _ Framing = BedrockFraming{}
var _ Framing = SSEFraming{}
