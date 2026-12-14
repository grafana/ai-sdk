package ecmascript

import "strings"

// TrimSpace applies ECMAScript String.prototype.trim, which removes U+FEFF but not U+0085.
func TrimSpace(text string) string {
	return strings.TrimFunc(text, IsSpace)
}

// IsSpace reports whether r matches ECMAScript regular expression whitespace.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00a0', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	default:
		return r >= '\u2000' && r <= '\u200a'
	}
}
