package clientagent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeCodeHints(t *testing.T) {
	const session = "Ab-01_Z"
	for _, tc := range []struct {
		name    string
		headers http.Header
		want    Hints
	}{
		{name: "missing"},
		{name: "not user agent", headers: http.Header{"User-Agent": {"claude-code"}, "X-Claude-Code-Parent-Agent-Id": {"other"}}},
		{name: "session only", headers: http.Header{"x-CLAUDE-code-session-id": {session}}, want: Hints{Agent: ClaudeCode, SessionID: session}},
		{name: "min session", headers: http.Header{claudeSessionHeader: {"Z"}}, want: Hints{Agent: ClaudeCode, SessionID: "Z"}},
		{name: "max session", headers: http.Header{claudeSessionHeader: {strings.Repeat("z", 128)}}, want: Hints{Agent: ClaudeCode, SessionID: strings.Repeat("z", 128)}},
		{name: "oversize", headers: http.Header{claudeSessionHeader: {strings.Repeat("z", 129)}}},
		{name: "empty", headers: http.Header{claudeSessionHeader: {""}}},
		{name: "no values", headers: http.Header{claudeSessionHeader: nil}},
		{name: "space", headers: http.Header{claudeSessionHeader: {" a "}}},
		{name: "control", headers: http.Header{claudeSessionHeader: {"a\tb"}}},
		{name: "unicode", headers: http.Header{claudeSessionHeader: {"café"}}},
		{name: "punctuation", headers: http.Header{claudeSessionHeader: {"a.b"}}},
		{name: "coalesced session", headers: http.Header{claudeSessionHeader: {"a,b"}}},
		{name: "duplicate session", headers: http.Header{claudeSessionHeader: {"a", "a"}}},
		{name: "case conflict session", headers: http.Header{claudeSessionHeader: {"a"}, "x-claude-code-session-id": {"b"}}},
		{name: "class only", headers: http.Header{"x-claude-code-request-CLASS": {"auxiliary"}}, want: Hints{Agent: ClaudeCode, Class: Auxiliary}},
		{name: "malformed session with valid class", headers: http.Header{claudeSessionHeader: {"???"}, claudeClassHeader: {"subagent"}}, want: Hints{Agent: ClaudeCode, Class: Subagent}},
		{name: "unknown class with valid session", headers: http.Header{claudeSessionHeader: {session}, claudeClassHeader: {"unknown"}}, want: Hints{Agent: ClaudeCode, SessionID: session}},
		{name: "coalesced class", headers: http.Header{claudeClassHeader: {"main,subagent"}}},
		{name: "duplicate class", headers: http.Header{claudeClassHeader: {"main", "main"}}},
		{name: "case conflict class", headers: http.Header{claudeClassHeader: {"main"}, "x-claude-code-request-class": {"workflow"}}},
		{name: "no case normalization", headers: http.Header{claudeClassHeader: {"Main"}}},
		{name: "no space normalization", headers: http.Header{claudeClassHeader: {" main "}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, claudeCodeHints(tc.headers))
		})
	}
	for class, want := range map[string]RequestClass{"main": Main, "subagent": Subagent, "workflow": Workflow, "compaction": Compaction, "auxiliary": Auxiliary} {
		t.Run(class, func(t *testing.T) {
			assert.Equal(t, Hints{Agent: ClaudeCode, SessionID: session, Class: want}, claudeCodeHints(http.Header{claudeSessionHeader: {session}, claudeClassHeader: {class}}))
		})
	}
}

func TestMiddleware_ContextSnapshot(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Header.Set(claudeSessionHeader, "snapshot")
	handler := Middleware(Messages, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hints, ok := FromContext(r.Context())
		require.True(t, ok)
		assert.Equal(t, Hints{Agent: ClaudeCode, SessionID: "snapshot"}, hints)
		hints.SessionID = "changed"
		assert.Equal(t, "changed", hints.SessionID)
		again, ok := FromContext(r.Context())
		assert.True(t, ok)
		assert.Equal(t, "snapshot", again.SessionID)
		assert.Equal(t, "snapshot", r.Header.Get(claudeSessionHeader))
	}))
	handler.ServeHTTP(httptest.NewRecorder(), request)
	_, ok := FromContext(request.Context())
	assert.False(t, ok)
}
