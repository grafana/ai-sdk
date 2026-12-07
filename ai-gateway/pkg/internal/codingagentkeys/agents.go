package codingagentkeys

import (
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Agent is a coding agent a key can be issued for.
type Agent string

const (
	// AgentClaudeCode is Claude Code.
	AgentClaudeCode Agent = "claude-code"
	// AgentOpenCode is OpenCode.
	AgentOpenCode Agent = "opencode"
	// AgentPi is Pi.
	AgentPi Agent = "pi"
	// AgentCodex is Codex.
	AgentCodex Agent = "codex"
)

// Agents returns the closed set of agents, in display order. No ID is a
// hyphen-delimited prefix of another, so no two (agent, user) pairs share an
// account name.
func Agents() []Agent {
	return []Agent{AgentClaudeCode, AgentOpenCode, AgentPi, AgentCodex}
}

// ParseAgent returns the agent with this exact ID.
func ParseAgent(id string) (Agent, bool) {
	agent := Agent(id)
	return agent, slices.Contains(Agents(), agent)
}

const accountPrefix = "coding-agent-"

// userUIDPattern is what Grafana accepts as a user UID.
var userUIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ValidUserUID reports whether uid is a UID Grafana can have issued.
func ValidUserUID(uid string) bool { return userUIDPattern.MatchString(uid) }

// AccountName returns the name of the service account that holds an agent's
// keys for a user: coding-agent-<agent>-<user UID>.
func AccountName(agent Agent, userUID string) string {
	return accountPrefix + string(agent) + "-" + userUID
}

// Roles names the two roles a coding-agent service account holds.
type Roles struct {
	// Invoker is the model invoker role the plugin manifest declares.
	Invoker string
	// AppAccess is the Gateway-only role that holds the app access permission
	// for this plugin, which the plugin API requires of every caller.
	AppAccess string
}

// AppAccessRoleSlug is the role name plugin.json declares for the app access
// role; Grafana derives the role's name from it.
const AppAccessRoleSlug = "coding-agent-access"

// NewRoles returns the roles for a plugin ID and manifest API group.
func NewRoles(pluginID, group string) Roles {
	return Roles{
		Invoker:   "fixed:" + group + ":aigateway:modelinvoker",
		AppAccess: "plugins:" + pluginID + ":" + AppAccessRoleSlug,
	}
}

// Names returns the role names, sorted.
func (r Roles) Names() []string {
	names := []string{r.Invoker, r.AppAccess}
	slices.Sort(names)
	return names
}

// UIDs returns the role UIDs, in the order of [Roles.Names].
func (r Roles) UIDs() []string {
	names := r.Names()
	uids := make([]string, len(names))
	for i, name := range names {
		uids[i] = RoleUID(name)
	}
	return uids
}

// RoleUID returns the UID Grafana gives a registered role: the name's first
// segment, an underscore, and the unpadded URL-safe base64 of the SHA-1 of
// the name. The hash derives an identifier; it protects nothing.
func RoleUID(name string) string {
	prefix, _, _ := strings.Cut(name, ":")
	digest := sha1.Sum([]byte(name))
	return fmt.Sprintf("%s_%s", prefix, base64.RawURLEncoding.EncodeToString(digest[:]))
}
