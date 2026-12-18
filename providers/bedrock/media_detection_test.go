package bedrock

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildRequest_DetectedMediaWire(t *testing.T) {
	tests := []struct {
		name      string
		mediaType string
		data      string
		want      string
	}{
		{"png with payload past sniff limit", "image/*", "\x89PNG PNG payload past limit", `{"image":{"format":"png","source":{"bytes":"iVBORyBQTkcgcGF5bG9hZCBwYXN0IGxpbWl0"}}}`},
		{"short gif prefix", "image", "GIF", `{"image":{"format":"gif","source":{"bytes":"R0lG"}}}`},
		{"webp with wildcard bytes", "image/", "RIFF\x01\x02\xff\x00WEBP", `{"image":{"format":"webp","source":{"bytes":"UklGRgEC/wBXRUJQ"}}}`},
		{"pdf", "application", "%PDF", `{"document":{"format":"pdf","name":"document-1","source":{"bytes":"JVBERg=="}}}`},
		{"webm", "video", "\x1a\x45\xdf\xa3", `{"video":{"format":"webm","source":{"bytes":"GkXfow=="}}}`},
		{"mp4 wins over quicktime prefix", "video", "\x00\x00\x00\x14ftypqt", `{"video":{"format":"mp4","source":{"bytes":"AAAAFGZ0eXBxdA=="}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, input := range []struct {
				name string
				data provider.DataContent
			}{
				{"raw", provider.DataContent{Bytes: []byte(tt.data)}},
				{"base64", provider.DataContent{Base64: base64.StdEncoding.EncodeToString([]byte(tt.data))}},
			} {
				t.Run(input.name, func(t *testing.T) {
					req, warnings, _ := mustBuildRequest(t, testAnthropicModel, provider.CallOptions{
						Prompt: []provider.Message{provider.NewUserMessage(provider.FilePart(tt.mediaType, input.data))},
					})
					require.Len(t, req.Messages, 1)
					require.Len(t, req.Messages[0].Content, 1)
					got, err := json.Marshal(req.Messages[0].Content[0])
					require.NoError(t, err)
					assert.JSONEq(t, tt.want, string(got))
					assert.Empty(t, warnings)
				})
			}
		})
	}
}

func TestBuildRequest_DetectedToolResultMediaWire(t *testing.T) {
	req, warnings, _ := mustBuildRequest(t, testAnthropicModel, toolResultFileCallOptions(provider.ToolResultContentValue{
		Type:      provider.ToolContentFile,
		MediaType: "video",
		Data:      &provider.DataContent{Base64: "GkXfow=="},
	}))
	result := req.Messages[0].Content[0].ToolResult
	require.NotNil(t, result)
	require.Len(t, result.Content, 1)
	got, err := json.Marshal(result.Content[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"video":{"format":"webm","source":{"bytes":"GkXfow=="}}}`, string(got))
	assert.Empty(t, warnings)
}

func TestBuildRequest_MediaDetectionKeepsRejections(t *testing.T) {
	tests := []struct {
		name        string
		mediaType   string
		data        provider.DataContent
		wantError   string
		unsupported bool
	}{
		{"truncated webp", "image", provider.DataContent{Bytes: []byte("RIFF\x00\x00\x00\x00WEB")}, "could not be auto-detected", false},
		{"wrong top level", "image", provider.DataContent{Bytes: []byte("%PDF")}, "could not be auto-detected", false},
		{"unsupported audio top level", "audio", provider.DataContent{Bytes: []byte("\xff\xfb")}, "could not be auto-detected", false},
		{"avi not inferred", "video", provider.DataContent{Bytes: []byte("RIFF\x00\x00\x00\x00AVI ")}, "could not be auto-detected", false},
		{"flv not inferred", "video", provider.DataContent{Bytes: []byte("FLV\x01")}, "could not be auto-detected", false},
		{"id3 is not skipped", "image", provider.DataContent{Bytes: []byte("ID3\x00\x00\x00\x00\x00\x00\x00\x89PNG")}, "could not be auto-detected", false},
		{"bmp inferred but not supported", "image", provider.DataContent{Bytes: []byte("BM")}, `image media type "image/bmp" is not supported`, true},
		{"avif with different box size not inferred", "image", provider.DataContent{Bytes: []byte("\x00\x00\x00\x1cftypavif")}, "could not be auto-detected", false},
		{"malformed base64 prefix", "image", provider.DataContent{Base64: "iVBORw%%"}, "decoding file data", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, err := buildRequest(testAnthropicModel, provider.CallOptions{
				Prompt: []provider.Message{provider.NewUserMessage(provider.FilePart(tt.mediaType, tt.data))},
			})
			require.ErrorContains(t, err, tt.wantError)
			if tt.unsupported {
				assert.ErrorIs(t, err, provider.ErrUnsupportedFunctionality)
			} else {
				assert.NotErrorIs(t, err, provider.ErrUnsupportedFunctionality)
			}
		})
	}
}
