package gateway

import (
	"context"
	"net/http"
)

const (
	claudeSessionHeader  = "X-Claude-Code-Session-Id"
	maxAgentSessionBytes = 128
)

type clientAgentKind string

const clientAgentClaudeCode clientAgentKind = "claude-code"

type clientAgentHint struct {
	agent     clientAgentKind
	sessionID string
}

type clientAgentHintKey struct{}

func withClaudeCodeHint(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if hint, ok := claudeCodeHint(request.Header); ok {
			request = request.WithContext(context.WithValue(request.Context(), clientAgentHintKey{}, hint))
		}
		next.ServeHTTP(w, request)
	})
}

func claudeCodeHint(headers http.Header) (clientAgentHint, bool) {
	var sessionID string
	for name, values := range headers {
		if http.CanonicalHeaderKey(name) != claudeSessionHeader {
			continue
		}
		if sessionID != "" || len(values) != 1 || !validAgentSessionID(values[0]) {
			return clientAgentHint{}, false
		}
		sessionID = values[0]
	}
	if sessionID == "" {
		return clientAgentHint{}, false
	}
	return clientAgentHint{agent: clientAgentClaudeCode, sessionID: sessionID}, true
}

func validAgentSessionID(id string) bool {
	if len(id) == 0 || len(id) > maxAgentSessionBytes {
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
