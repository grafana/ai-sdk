package codingagentkeys

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAgents_AreAClosedSetWithoutNameCollisions(t *testing.T) {
	assert.Equal(t, []Agent{"claude-code", "opencode", "pi", "codex"}, Agents())
	for _, agent := range Agents() {
		parsed, ok := ParseAgent(string(agent))
		assert.True(t, ok, agent)
		assert.Equal(t, agent, parsed)
	}
	for _, id := range []string{"", "claude", "Claude-Code", " pi", "pi ", "codex-", "copilot", "claude-code-x"} {
		_, ok := ParseAgent(id)
		assert.False(t, ok, id)
	}
	for _, a := range Agents() {
		for _, b := range Agents() {
			if a != b {
				assert.False(t, strings.HasPrefix(string(b), string(a)+"-"), "%s is a hyphen-delimited prefix of %s", a, b)
			}
		}
	}
	uids := []string{"u1", "code", "x", "code-x", "claude-code-x", "pi", "pi-1", "1", "a-b_c", strings.Repeat("z", 40)}
	seen := map[string]string{}
	for _, agent := range Agents() {
		for _, uid := range uids {
			name := AccountName(agent, uid)
			key := string(agent) + "/" + uid
			assert.NotContains(t, seen, name, "%s collides with %s", key, seen[name])
			seen[name] = key
			assert.True(t, strings.HasPrefix(name, "coding-agent-"+string(agent)+"-"))
			assert.True(t, strings.HasSuffix(name, "-"+uid))
		}
	}
}

func TestValidUserUID(t *testing.T) {
	for _, uid := range []string{"u1", "ce9x8yzabc12", "a-b_c", strings.Repeat("a", 40)} {
		assert.True(t, ValidUserUID(uid), uid)
	}
	for _, uid := range []string{"", " ", "a b", "a/b", "a:b", "a\nb", "ü", strings.Repeat("a", 41)} {
		assert.False(t, ValidUserUID(uid), uid)
	}
}

func TestRoles_NamesAndUIDs(t *testing.T) {
	roles := NewRoles("grafana-aigateway-app", "aigateway.ext.grafana.app")
	assert.Equal(t, "fixed:aigateway.ext.grafana.app:aigateway:modelinvoker", roles.Invoker)
	assert.Equal(t, "plugins:grafana-aigateway-app:coding-agent-access", roles.AppAccess)
	assert.Equal(t, []string{roles.Invoker, roles.AppAccess}, roles.Names())
	assert.Equal(t, []string{"fixed_o0IJLvLYnNCPsE4VEuV2oFTJDQg", "plugins_j_fwdfE6hOBNgLvVGLUC2kEvR40"}, roles.UIDs(),
		"the UIDs Grafana derives from the role names")
}
