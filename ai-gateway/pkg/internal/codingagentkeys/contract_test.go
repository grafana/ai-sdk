package codingagentkeys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
)

type pluginPermission struct {
	Action string `json:"action"`
	Scope  string `json:"scope"`
}

type pluginJSON struct {
	ID  string `json:"id"`
	IAM struct {
		Permissions []pluginPermission `json:"permissions"`
	} `json:"iam"`
	Roles []struct {
		Role struct {
			Name        string             `json:"name"`
			Permissions []pluginPermission `json:"permissions"`
		} `json:"role"`
		Grants []string `json:"grants"`
	} `json:"roles"`
}

func loadPluginJSON(t *testing.T) pluginJSON {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "src", "plugin.json"))
	require.NoError(t, err)
	var plugin pluginJSON
	require.NoError(t, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "%PLUGIN_ID%", testPluginID)), &plugin))
	return plugin
}

func permissionSet(permissions []pluginPermission) []string {
	set := make([]string, len(permissions))
	for i, permission := range permissions {
		set[i] = permission.Action + " " + permission.Scope
	}
	slices.Sort(set)
	return set
}

// invokerActions are the RBAC actions the manifest's model invoker role grants,
// named as Grafana names them: <group>/<resource>[/<subresource>]:<verb>.
func invokerActions(t *testing.T) []string {
	t.Helper()
	data := manifestdata.LocalManifest().ManifestData
	role, ok := data.Roles["aigateway:modelinvoker"]
	require.True(t, ok)
	var actions []string
	for _, kind := range role.Kinds {
		base, sub, hasSub := strings.Cut(kind.Kind, "/")
		require.Equal(t, "ModelCatalog", base)
		resource := "modelcatalogs"
		if hasSub {
			resource += "/" + sub
		}
		for _, verb := range kind.Verbs {
			actions = append(actions, data.Group+"/"+resource+":"+verb)
		}
	}
	slices.Sort(actions)
	return actions
}

func TestPluginJSON_DeclaresTheDelegationBoundary(t *testing.T) {
	plugin := loadPluginJSON(t)
	require.Equal(t, testPluginID, plugin.ID)
	appAccess := pluginPermission{Action: "plugins.app:access", Scope: "plugins:id:" + testPluginID}

	want := []pluginPermission{
		{Action: "serviceaccounts:create"},
		{Action: "serviceaccounts:read", Scope: "serviceaccounts:*"},
		{Action: "serviceaccounts:write", Scope: "serviceaccounts:*"},
		{Action: "serviceaccounts:delete", Scope: "serviceaccounts:*"},
		{Action: "users.roles:read", Scope: "users:*"},
		{Action: "users.roles:add", Scope: "permissions:type:delegate"},
		{Action: "users.roles:remove", Scope: "permissions:type:delegate"},
		appAccess,
	}
	for _, action := range invokerActions(t) {
		want = append(want, pluginPermission{Action: action})
	}
	assert.Equal(t, permissionSet(want), permissionSet(plugin.IAM.Permissions),
		"the plugin's account may manage service accounts and hand out only the invoker actions and this plugin's app access")

	require.Len(t, plugin.Roles, 1)
	role := plugin.Roles[0]
	assert.Empty(t, role.Grants, "no basic role holds the Gateway-only role")
	assert.Equal(t, []pluginPermission{appAccess}, role.Role.Permissions, "the role holds only app access to this plugin")
	slug := strings.ReplaceAll(strings.ToLower(role.Role.Name), " ", "-")
	assert.Equal(t, AppAccessRoleSlug, slug)
	assert.Equal(t, "plugins:"+testPluginID+":"+slug, NewRoles(testPluginID, testGroup).AppAccess)
}

func TestKeyPermissions_AreInvokingOnly(t *testing.T) {
	data := manifestdata.LocalManifest().ManifestData
	assert.Equal(t, testGroup, data.Group)
	assert.Equal(t, "fixed:"+data.Group+":aigateway:modelinvoker", NewRoles(testPluginID, data.Group).Invoker)

	actions := invokerActions(t)
	assert.Equal(t, []string{
		testGroup + "/modelcatalogs/chat-completions:get",
		testGroup + "/modelcatalogs/config:get",
		testGroup + "/modelcatalogs/language-model:get",
		testGroup + "/modelcatalogs/messages:get",
		testGroup + "/modelcatalogs:get",
	}, actions)
	for _, action := range actions {
		assert.True(t, strings.HasSuffix(action, ":get"), "%s is a read, never a catalog write", action)
	}

	writer, ok := data.Roles["aigateway:catalogwriter"]
	require.True(t, ok)
	assert.NotEmpty(t, writer.Kinds)
	assert.NotContains(t, data.Roles["aigateway:modelinvoker"].Kinds, writer.Kinds[0], "the invoker role holds none of the writer's grants")
	for _, kind := range data.Roles["aigateway:modelinvoker"].Kinds {
		assert.Nil(t, kind.PermissionSet, "the invoker role lists verbs, not a permission set that could widen")
		assert.Equal(t, []string{"get"}, kind.Verbs)
	}
}
