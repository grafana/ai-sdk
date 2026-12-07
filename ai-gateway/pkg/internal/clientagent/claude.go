package clientagent

import "net/http"

const (
	claudeSessionHeader = "X-Claude-Code-Session-Id"
	claudeClassHeader   = "X-Claude-Code-Request-Class"
	maxSessionBytes     = 128
)

func claudeCodeHints(headers http.Header) Hints {
	var hints Hints
	if id := singleHeader(headers, claudeSessionHeader); validSessionID(id) {
		hints.SessionID = id
	}
	switch class := RequestClass(singleHeader(headers, claudeClassHeader)); class {
	case Main, Subagent, Workflow, Compaction, Auxiliary:
		hints.Class = class
	}
	if hints.SessionID != "" || hints.Class != "" {
		hints.Agent = ClaudeCode
	}
	return hints
}

func singleHeader(headers http.Header, canonicalName string) string {
	var value string
	for name, values := range headers {
		if http.CanonicalHeaderKey(name) != canonicalName {
			continue
		}
		if value != "" || len(values) != 1 || values[0] == "" {
			return ""
		}
		value = values[0]
	}
	return value
}

func validSessionID(id string) bool {
	if len(id) == 0 || len(id) > maxSessionBytes {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
