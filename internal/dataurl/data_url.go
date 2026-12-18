package dataurl

import "strings"

const (
	scheme       = "data:"
	base64Marker = "base64"
)

// URL holds raw data URL components, without interpreting MIME syntax or decoding the payload.
type URL struct {
	MediaHeader  string
	Payload      string
	Base64Marker string
}

// HasScheme reports whether raw begins with the data URL scheme.
func HasScheme(raw string) bool {
	return len(raw) >= len(scheme) && strings.EqualFold(raw[:len(scheme)], scheme)
}

// Parse separates the scheme, media header, optional terminal marker, and payload.
func Parse(raw string) (URL, bool) {
	if !HasScheme(raw) {
		return URL{}, false
	}
	header, payload, ok := strings.Cut(raw[len(scheme):], ",")
	if !ok {
		return URL{}, false
	}
	parsed := URL{MediaHeader: header, Payload: payload}
	if i := strings.LastIndexByte(header, ';'); i >= 0 && strings.EqualFold(strings.TrimSpace(header[i+1:]), base64Marker) {
		parsed.MediaHeader = header[:i]
		parsed.Base64Marker = header[i+1:]
	}
	return parsed, true
}

// IsBase64 reports whether the raw marker is a bare, case-insensitive "base64" token.
func (u URL) IsBase64() bool {
	return len(u.Base64Marker) == len(base64Marker) && strings.EqualFold(u.Base64Marker, base64Marker)
}
