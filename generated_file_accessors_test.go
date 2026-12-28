package aisdk

import (
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneratedFile_Accessors(t *testing.T) {
	const svg = `<svg>héllo</svg>`
	const encoded = "PHN2Zz5ow6lsbG88L3N2Zz4="

	tests := []struct {
		name   string
		file   GeneratedFile
		text   string
		base64 string
	}{
		{"data only", GeneratedFile{Data: []byte(svg)}, svg, encoded},
		{"base64 only", GeneratedFile{Base64: encoded}, svg, encoded},
		{"data wins", GeneratedFile{Data: []byte(svg), Base64: "aWdub3JlZA=="}, svg, encoded},
		{"empty", GeneratedFile{}, "", ""},
		{"empty data", GeneratedFile{Data: []byte{}}, "", ""},
		{"byte order mark", GeneratedFile{Data: []byte("\xef\xbb\xbfhi")}, "hi", "77u/aGk="},
		{"invalid UTF-8", GeneratedFile{Data: []byte{'a', 0xff, 'b'}}, "a\uFFFDb", "Yf9i"},
		{"adjacent invalid bytes", GeneratedFile{Data: []byte{0xff, 0xff}}, "\uFFFD\uFFFD", "//8="},
		{"truncated sequence", GeneratedFile{Data: []byte{0xe2, 0x82, 'a'}}, "\uFFFDa", "4oJh"},
		{"surrogate", GeneratedFile{Data: []byte{0xed, 0xa0, 0x80}}, "\uFFFD\uFFFD\uFFFD", "7aCA"},
		{"unpadded base64", GeneratedFile{Base64: "aGk"}, "hi", "aGk"},
		{"URL-safe base64", GeneratedFile{Base64: "Pz8_"}, "???", "Pz8_"},
		{"trailing newline", GeneratedFile{Base64: "aGk=\r\n"}, "hi", "aGk=\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, err := tt.file.Text()
			require.NoError(t, err)
			assert.Equal(t, tt.text, text)
			assert.Equal(t, tt.base64, tt.file.Base64String())
		})
	}
}

func TestGeneratedFile_InvalidBase64(t *testing.T) {
	for _, encoded := range []string{"not base64!", "YQ=", "====", "aGk=="} {
		file := GeneratedFile{Base64: encoded}

		_, err := file.Bytes()
		require.ErrorContains(t, err, "decoding generated file", encoded)
		_, err = file.Text()
		require.Error(t, err, encoded)
	}
}

func TestGeneratedFile_StreamedAndUnaryMatch(t *testing.T) {
	streamed := generatedFileFromStreamData(&provider.StreamFileData{Type: provider.StreamFileDataTypeData, Base64: "aGVsbG8="}, "text/plain")
	unary := generatedFileFromDataContent(&provider.DataContent{Bytes: []byte("hello")}, "text/plain")

	streamedBytes, err := streamed.Bytes()
	require.NoError(t, err)
	unaryBytes, err := unary.Bytes()
	require.NoError(t, err)
	assert.Equal(t, unaryBytes, streamedBytes)

	streamedText, err := streamed.Text()
	require.NoError(t, err)
	unaryText, err := unary.Text()
	require.NoError(t, err)
	assert.Equal(t, unaryText, streamedText)
}
