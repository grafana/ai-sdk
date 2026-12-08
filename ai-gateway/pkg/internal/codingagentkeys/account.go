package codingagentkeys

import (
	"regexp"
	"slices"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

const accountPrefix = "coding-agent-"

// userUIDPattern is what Grafana accepts as a user UID.
var userUIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ValidUserUID reports whether uid is a UID Grafana can have issued.
func ValidUserUID(uid string) bool { return userUIDPattern.MatchString(uid) }

// AccountName returns the name of the service account that holds a user's
// keys: coding-agent-<user UID>. A key works for every coding agent, so a user
// has one account, not one for each agent.
func AccountName(userUID string) string {
	return accountPrefix + userUID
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
		uids[i] = grafanaapi.RoleUID(name)
	}
	return uids
}
