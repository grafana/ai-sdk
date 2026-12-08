package codingagentkeys

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAccountName_IsDerivedFromTheUserAlone(t *testing.T) {
	uids := []string{"u1", "u12", "code", "claude-code", "claude-code-u1", "pi-1", "1", "a-b_c", "coding-agent-u1", strings.Repeat("z", 40)}
	seen := map[string]string{}
	for _, uid := range uids {
		name := AccountName(uid)
		assert.Equal(t, "coding-agent-"+uid, name)
		assert.NotContains(t, seen, name, "%s collides with %s", uid, seen[name])
		seen[name] = uid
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
