package clientagent

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtract_ChatCompletions(t *testing.T) {
	const (
		openSession = "X-Opencode-Session-Id"
		piSession   = "X-Session-Affinity"
		piMarker    = "X-Grafana-Coding-Agent"
		id          = "id-123_abc"
	)
	for _, tc := range []struct {
		name    string
		headers http.Header
		want    Agent
	}{
		{"OpenCode", http.Header{"x-opencode-session-ID": {id}}, OpenCode},
		{"Pi", http.Header{piMarker: {"pi"}, piSession: {id}}, Pi},
		{"OpenCode affinity alias", http.Header{openSession: {id}, piSession: {"alias"}}, OpenCode},
		{"Conflicting agents", http.Header{openSession: {id}, piMarker: {"pi"}, piSession: {id}}, ""},
		{"OpenCode parent only", http.Header{"X-Opencode-Parent-Session-Id": {id}}, ""},
		{"Affinity alone", http.Header{piSession: {id}}, ""},
		{"Marker alone", http.Header{piMarker: {"pi"}}, ""},
		{"Case-sensitive Pi", http.Header{piMarker: {"Pi"}, piSession: {id}}, ""},
		{"Multiple Pi markers", http.Header{piMarker: {"pi", "pi"}, piSession: {id}}, ""},
		{"Multiple affinities", http.Header{piMarker: {"pi"}, piSession: {id + ",other"}}, ""},
		{"Invalid byte", http.Header{openSession: {id + " "}}, ""},
		{"Too long", http.Header{openSession: {strings.Repeat("s", maxSessionBytes+1)}}, ""},
		{"Multiple OpenCode sessions", http.Header{openSession: {id, id}}, ""},
		{"Multiple OpenCode session keys", http.Header{openSession: {id}, "x-opencode-session-id": {id}}, ""},
		{"Claude on Chat", http.Header{claudeSessionHeader: {id}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := Hints{}
			if tc.want != "" {
				want = Hints{Agent: tc.want, SessionID: id}
			}
			assert.Equal(t, want, extract(ChatCompletions, tc.headers))
			assert.Equal(t, Hints{}, extract(ProviderWire, tc.headers))
		})
	}
}

func TestExtract_Responses(t *testing.T) {
	const (
		marker  = "X-Grafana-Coding-Agent"
		session = "Session-Id"
		id      = "019c12c5-aa00-7bef-bc9f-aa5fb44de237"
	)
	for _, tc := range []struct {
		name    string
		headers http.Header
		want    Hints
	}{
		{"Codex", http.Header{"x-grafana-coding-agent": {"codex"}, "session-id": {id}}, Hints{Agent: Codex, SessionID: id}},
		{"Session alone", http.Header{session: {id}}, Hints{}},
		{"Marker alone", http.Header{marker: {"codex"}}, Hints{}},
		{"Wrong agent case", http.Header{marker: {"Codex"}, session: {id}}, Hints{}},
		{"Thread alone", http.Header{marker: {"codex"}, "Thread-Id": {id}}, Hints{}},
		{"Invalid session", http.Header{marker: {"codex"}, session: {id + ",other"}}, Hints{}},
		{"Repeated marker", http.Header{marker: {"codex", "codex"}, session: {id}}, Hints{}},
		{"Repeated session", http.Header{marker: {"codex"}, session: {id, id}}, Hints{}},
		{"Repeated session keys", http.Header{marker: {"codex"}, session: {id}, "session-id": {id}}, Hints{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, extract(Responses, tc.headers))
			assert.Equal(t, Hints{}, extract(Messages, tc.headers))
			assert.Equal(t, Hints{}, extract(ChatCompletions, tc.headers))
			assert.Equal(t, Hints{}, extract(ProviderWire, tc.headers))
		})
	}
}

func TestHints_Attribution(t *testing.T) {
	const principal, catalog, id = "service-account:uid", "team", "session-id"
	h := Hints{Agent: ClaudeCode, SessionID: id}
	conv, agent := h.Attribution(principal, catalog)
	require.Regexp(t, "^[a-f0-9]{64}$", conv)
	assert.Equal(t, "claude-code", agent)
	got, name := (Hints{Agent: ClaudeCode, SessionID: id, Class: Subagent}).Attribution(principal, catalog)
	assert.Equal(t, conv, got)
	assert.Equal(t, "claude-code/subagent", name)
	for _, tc := range []struct {
		principal, catalog string
		h                  Hints
	}{
		{"user:uid", catalog, h},
		{"service-account:other", catalog, h},
		{principal, "team-other", h},
		{principal, catalog, Hints{Agent: Pi, SessionID: id}},
		{principal, catalog, Hints{Agent: Codex, SessionID: id}},
		{principal, catalog, Hints{Agent: ClaudeCode, SessionID: "other-session"}},
	} {
		other, _ := tc.h.Attribution(tc.principal, tc.catalog)
		assert.NotEqual(t, conv, other)
	}
	a, _ := h.Attribution("service-account:uidpart", "team")
	b, _ := h.Attribution("service-account:uid", "partteam")
	assert.NotEqual(t, a, b)
	got, name = (Hints{Agent: ClaudeCode, Class: Subagent}).Attribution(principal, catalog)
	assert.Empty(t, got)
	assert.Empty(t, name)
	got, name = h.Attribution("", catalog)
	assert.Empty(t, got)
	assert.Empty(t, name)
}
