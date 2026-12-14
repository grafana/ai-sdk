package openaicompatible

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/grafana/ai-sdk/internal/mediatype"
	"github.com/grafana/ai-sdk/provider"
	textunicode "golang.org/x/text/encoding/unicode"
)

var toolBase64Normalizer = strings.NewReplacer("-", "+", "_", "/", "\t", "", "\n", "", "\f", "", "\r", "", " ", "")

func decodeToolBase64(encoded string) ([]byte, error) {
	value := toolBase64Normalizer.Replace(encoded)
	encoding := base64.StdEncoding
	if len(value)%4 != 0 {
		encoding = base64.RawStdEncoding
	}
	return encoding.DecodeString(value)
}

func decodeToolTextFile(data *provider.DataContent) (string, error) {
	raw := data.Bytes
	if raw == nil {
		var err error
		raw, err = decodeToolBase64(data.Base64)
		if err != nil {
			return "", fmt.Errorf("openai: decoding text file base64: %w", err)
		}
	}
	decoded, err := textunicode.UTF8BOM.NewDecoder().Bytes(raw)
	if err != nil {
		return "", fmt.Errorf("openai: decoding tool text file: %w", err)
	}
	return string(decoded), nil
}

func sniffToolMediaType(data *provider.DataContent, topLevel string) (string, error) {
	const (
		sniffBytes     = 18
		id3ScanBytes   = 128*1024 + 12
		id3HeaderBytes = 10
	)
	read := func(limit int) ([]byte, error) {
		if data.Bytes != nil {
			return data.Bytes[:min(len(data.Bytes), limit)], nil
		}
		encoded := data.Base64[:min(len(data.Base64), base64.StdEncoding.EncodedLen(limit))]
		b, err := decodeToolBase64(encoded)
		if err != nil {
			return nil, fmt.Errorf("openai: decoding file media signature: %w", err)
		}
		return b[:min(len(b), limit)], nil
	}
	raw, err := read(sniffBytes)
	if err != nil {
		return "", err
	}
	prefix := raw
	if len(raw) > id3HeaderBytes && bytes.HasPrefix(raw, []byte("ID3")) {
		offset := id3HeaderBytes + (int(raw[6]&0x7f)<<21 | int(raw[7]&0x7f)<<14 | int(raw[8]&0x7f)<<7 | int(raw[9]&0x7f))
		raw, err = read(id3ScanBytes)
		if err != nil {
			return "", err
		}
		prefix = raw[min(len(raw), offset):]
	}
	if topLevel == "image" {
		return sniffToolImage(prefix), nil
	}
	if topLevel == "audio" && len(prefix) >= 2 && prefix[0] == 0xff {
		switch prefix[1] {
		case 0xf0, 0xf1, 0xf8, 0xf9:
			return "audio/aac", nil
		}
	}
	return mediatype.Detect(raw, "", topLevel), nil
}

func sniffToolImage(raw []byte) string {
	switch {
	case bytes.HasPrefix(raw, []byte("GIF87a")), bytes.HasPrefix(raw, []byte("GIF89a")):
		return "image/gif"
	case len(raw) >= 10 && string(raw[:2]) == "BM" && string(raw[6:10]) == "\x00\x00\x00\x00":
		return "image/bmp"
	case len(raw) >= 12 && string(raw[:3]) == "\x00\x00\x00":
		switch string(raw[4:12]) {
		case "ftypavif":
			return "image/avif"
		case "ftypheic":
			return "image/heic"
		}
	}
	return mediatype.MatchPrefix(raw, mediatype.PNG, mediatype.JPEG, mediatype.WebP,
		mediatype.TIFFLittleEndian, mediatype.TIFFBigEndian)
}
