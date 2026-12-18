package clientagent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

const sessionDomain = "grafana.ai-gateway.coding-agent.session.v1"

// BaseAgent maps closed generation names to the corresponding metric dimension.
func BaseAgent(name string) Agent {
	switch name {
	case string(ClaudeCode), claudeSubagent:
		return ClaudeCode
	case string(OpenCode):
		return OpenCode
	case string(Pi):
		return Pi
	case string(Codex):
		return Codex
	default:
		return ""
	}
}

// Attribution returns the customer conversation ID and closed agent name for
// a verified typed principal and the router-validated catalog.
func (h Hints) Attribution(principal, catalog string) (conversation, agent string) {
	if principal == "" || catalog == "" || h.Agent == "" || BaseAgent(string(h.Agent)) != h.Agent || !validSessionID(h.SessionID) {
		return "", ""
	}
	tuple := []byte(sessionDomain)
	for _, part := range []string{principal, catalog, string(h.Agent), h.SessionID} {
		tuple = binary.BigEndian.AppendUint64(tuple, uint64(len(part)))
		tuple = append(tuple, part...)
	}
	digest := sha256.Sum256(tuple)
	name := string(h.Agent)
	if h.Agent == ClaudeCode && h.Class == Subagent {
		name = claudeSubagent
	}
	return hex.EncodeToString(digest[:]), name
}
