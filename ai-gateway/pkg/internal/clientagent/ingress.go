// Package clientagent carries private, client-reported Gateway ingress hints.
package clientagent

import (
	"context"
	"net/http"
)

// Protocol describes an inference route's inbound protocol, not its client.
type Protocol string

const (
	// Messages is the Anthropic Messages protocol.
	Messages Protocol = "messages"
	// ChatCompletions is the OpenAI Chat Completions protocol.
	ChatCompletions Protocol = "chat-completions"
	// ProviderWire is the Gateway's ProviderWire protocol.
	ProviderWire Protocol = "providerwire"
)

// Agent is a recognized client-reported agent kind.
type Agent string

// ClaudeCode is the agent kind reported by the Claude Code profile.
const ClaudeCode Agent = "claude-code"

// RequestClass is an optional client-reported request classification.
type RequestClass string

const (
	// Main denotes a main-conversation request, not a verified user turn.
	Main RequestClass = "main"
	// Subagent denotes a subagent request.
	Subagent RequestClass = "subagent"
	// Workflow denotes a workflow request.
	Workflow RequestClass = "workflow"
	// Compaction denotes a compaction request.
	Compaction RequestClass = "compaction"
	// Auxiliary denotes an auxiliary request.
	Auxiliary RequestClass = "auxiliary"
)

// Hints is a value snapshot, not verified identity or evidence of a user turn.
// An empty SessionID cannot support session grouping; an empty Class is unknown.
type Hints struct {
	Agent     Agent
	SessionID string
	Class     RequestClass
}

type contextKey struct{}

// FromContext returns a copy of the private request hints, if present.
func FromContext(ctx context.Context) (Hints, bool) {
	hints, ok := ctx.Value(contextKey{}).(Hints)
	return hints, ok
}

// Middleware attaches hints for a catalog inference operation. The caller must
// mount it inside catalog parent validation and access checks.
func Middleware(protocol Protocol, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hints := extract(protocol, r.Header); hints.Agent != "" {
			r = r.WithContext(context.WithValue(r.Context(), contextKey{}, hints))
		}
		next.ServeHTTP(w, r)
	})
}

func extract(protocol Protocol, headers http.Header) Hints {
	switch protocol {
	case Messages:
		return claudeCodeHints(headers)
	default:
		return Hints{}
	}
}
