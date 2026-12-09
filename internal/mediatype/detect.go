package mediatype

import (
	"encoding/base64"
	"strings"
)

const (
	defaultSniffBytes = 18
	maxSignatureBytes = 12
	maxID3TagBytes    = 128 * 1024
	id3ScanBytes      = maxID3TagBytes + maxSignatureBytes
)

// Signature identifies one exact prefix pattern, not a MIME type.
type Signature uint8

// Shared prefix patterns. Providers select the signatures they already recognize.
const (
	GIF Signature = iota
	PNG
	JPEG
	WebP
	BMP
	TIFFLittleEndian
	TIFFBigEndian
	AVIF
	HEIC
	PDF
	VideoMP4
	VideoWebM
	QuickTime
	avi
	mp3FB
	mp3FA
	mp3F3
	mp3F2
	mp3E3
	mp3E2
	wav
	ogg
	flac
	aac
	audioWebM
	audioMP4
)

type signature struct {
	mediaType string
	prefix    []int
}

var signatureCatalog = [...]signature{
	GIF:              {"image/gif", []int{0x47, 0x49, 0x46}},
	PNG:              {"image/png", []int{0x89, 0x50, 0x4e, 0x47}},
	JPEG:             {"image/jpeg", []int{0xff, 0xd8}},
	WebP:             {"image/webp", []int{0x52, 0x49, 0x46, 0x46, -1, -1, -1, -1, 0x57, 0x45, 0x42, 0x50}},
	BMP:              {"image/bmp", []int{0x42, 0x4d}},
	TIFFLittleEndian: {"image/tiff", []int{0x49, 0x49, 0x2a, 0x00}},
	TIFFBigEndian:    {"image/tiff", []int{0x4d, 0x4d, 0x00, 0x2a}},
	AVIF:             {"image/avif", []int{0x00, 0x00, 0x00, 0x20, 0x66, 0x74, 0x79, 0x70, 0x61, 0x76, 0x69, 0x66}},
	HEIC:             {"image/heic", []int{0x00, 0x00, 0x00, 0x20, 0x66, 0x74, 0x79, 0x70, 0x68, 0x65, 0x69, 0x63}},
	PDF:              {"application/pdf", []int{0x25, 0x50, 0x44, 0x46}},
	VideoMP4:         {"video/mp4", []int{0x00, 0x00, 0x00, -1, 0x66, 0x74, 0x79, 0x70}},
	VideoWebM:        {"video/webm", []int{0x1a, 0x45, 0xdf, 0xa3}},
	QuickTime:        {"video/quicktime", []int{0x00, 0x00, 0x00, 0x14, 0x66, 0x74, 0x79, 0x70, 0x71, 0x74}},
	avi:              {"video/x-msvideo", []int{0x52, 0x49, 0x46, 0x46}},
	mp3FB:            {"audio/mpeg", []int{0xff, 0xfb}},
	mp3FA:            {"audio/mpeg", []int{0xff, 0xfa}},
	mp3F3:            {"audio/mpeg", []int{0xff, 0xf3}},
	mp3F2:            {"audio/mpeg", []int{0xff, 0xf2}},
	mp3E3:            {"audio/mpeg", []int{0xff, 0xe3}},
	mp3E2:            {"audio/mpeg", []int{0xff, 0xe2}},
	wav:              {"audio/wav", []int{0x52, 0x49, 0x46, 0x46, -1, -1, -1, -1, 0x57, 0x41, 0x56, 0x45}},
	ogg:              {"audio/ogg", []int{0x4f, 0x67, 0x67, 0x53}},
	flac:             {"audio/flac", []int{0x66, 0x4c, 0x61, 0x43}},
	aac:              {"audio/aac", []int{0x40, 0x15, 0x00, 0x00}},
	audioWebM:        {"audio/webm", []int{0x1a, 0x45, 0xdf, 0xa3}},
	audioMP4:         {"audio/mp4", []int{0x00, 0x00, 0x00, -1, 0x66, 0x74, 0x79, 0x70}},
}

// Detect identifies the media type from a bounded prefix of raw or base64 data.
func Detect(data []byte, encoded, topLevel string) string {
	return detect(topLevel, func(limit int) []byte {
		return decodePrefix(data, encoded, limit)
	})
}

// DetectTextPrefix detects a media type from literal or base64 byte prefixes.
// readPrefix returns at most the requested byte count and whether more text remains.
func DetectTextPrefix(topLevel string, encoded bool, readPrefix func(int) (string, bool)) string {
	return detect(topLevel, func(limit int) []byte {
		if !encoded {
			prefix, _ := readPrefix(limit)
			return []byte(prefix)
		}
		prefix, truncated := readPrefix(base64.StdEncoding.EncodedLen(limit))
		if decoded := decodePrefix(nil, prefix, limit); decoded != nil {
			return decoded
		}
		if !truncated || strings.Contains(prefix, "=") || !strings.ContainsAny(prefix, "\r\n") {
			return nil
		}
		prefix = strings.ReplaceAll(strings.ReplaceAll(prefix, "\r", ""), "\n", "")
		const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
		if len(prefix)%4 != 1 || !strings.ContainsRune(alphabet, rune(prefix[len(prefix)-1])) {
			return nil
		}
		return decodePrefix(nil, prefix[:len(prefix)-1], limit)
	})
}

func detect(topLevel string, readPrefix func(int) []byte) string {
	bytes := readPrefix(defaultSniffBytes)
	if hasID3(bytes) {
		bytes = stripID3(readPrefix(id3ScanBytes))
	}
	return MatchPrefix(bytes, signatures(topLevel)...)
}

// MatchPrefix returns the media type of the first matching signature at byte zero.
func MatchPrefix(data []byte, candidates ...Signature) string {
	for _, id := range candidates {
		if int(id) >= len(signatureCatalog) {
			continue
		}
		candidate := signatureCatalog[id]
		if hasSignature(data, candidate.prefix) {
			return candidate.mediaType
		}
	}
	return ""
}

func decodePrefix(data []byte, encoded string, maxBytes int) []byte {
	if len(data) > 0 {
		if len(data) > maxBytes {
			return data[:maxBytes]
		}
		return data
	}
	if encoded == "" {
		return nil
	}
	maxChars := base64.StdEncoding.EncodedLen(maxBytes)
	if len(encoded) > maxChars {
		encoded = encoded[:maxChars]
	}
	bytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		bytes, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			return nil
		}
	}
	if len(bytes) > maxBytes {
		return bytes[:maxBytes]
	}
	return bytes
}

func hasID3(data []byte) bool {
	return len(data) > 10 && data[0] == 0x49 && data[1] == 0x44 && data[2] == 0x33
}

func stripID3(data []byte) []byte {
	const headerSize = 10
	if len(data) < headerSize {
		return nil
	}
	size := (int(data[6]&0x7f) << 21) |
		(int(data[7]&0x7f) << 14) |
		(int(data[8]&0x7f) << 7) |
		int(data[9]&0x7f)
	offset := size + headerSize
	if offset > len(data) {
		return nil
	}
	return data[offset:]
}

func signatures(topLevel string) []Signature {
	switch topLevel {
	case "image":
		return []Signature{GIF, PNG, JPEG, WebP, BMP, TIFFLittleEndian, TIFFBigEndian, AVIF, HEIC}
	case "application":
		return []Signature{PDF}
	case "audio":
		return []Signature{mp3FB, mp3FA, mp3F3, mp3F2, mp3E3, mp3E2, wav, ogg, flac, aac, audioWebM, audioMP4}
	case "video":
		return []Signature{VideoMP4, VideoWebM, QuickTime, avi}
	default:
		return nil
	}
}

func hasSignature(data []byte, prefix []int) bool {
	if len(data) < len(prefix) {
		return false
	}
	for i, value := range prefix {
		if value >= 0 && data[i] != byte(value) {
			return false
		}
	}
	return true
}
