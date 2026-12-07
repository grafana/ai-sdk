package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const vertexCatalog = `providers:
  gcp:
    type: vertex
    project: sample-project
    location: us-east5
    auth: service-account
    serviceAccountKeyEnv: VERTEX_KEY
models:
  assistant-main:
    name: Assistant
    primary: {provider: gcp, publisher: anthropic, model: claude-future-13@latest}
    aliases: [assistant]
`

func TestVertexOperatorCatalog_Validate(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement, want string }{
		{"valid future model", "", "", ""},
		{"missing primary publisher", "publisher: anthropic, ", "", ".primary.publisher"},
		{"empty primary publisher", "publisher: anthropic", `publisher: ""`, ".primary.publisher"},
		{"null primary publisher", "publisher: anthropic", "publisher: null", ".primary.publisher"},
		{"wrong-case primary publisher", "publisher: anthropic", "publisher: Anthropic", ".primary.publisher"},
		{"unsupported primary publisher", "publisher: anthropic", "publisher: google", ".primary.publisher"},
		{"connection publisher", "type: vertex", "type: vertex\n    publisher: anthropic", "invalid YAML fields"},
		{"missing fallback publisher", "    aliases:", "    fallback: [{provider: gcp, model: claude-other}]\n    aliases:", ".fallback[0].publisher"},
		{"empty fallback publisher", "    aliases:", `    fallback: [{provider: gcp, publisher: "", model: claude-other}]
    aliases:`, ".fallback[0].publisher"},
		{"duplicate destination", "    aliases:", "    fallback: [{provider: gcp, publisher: anthropic, model: claude-future-13@latest}]\n    aliases:", "repeats a candidate"},
		{"deployment", "auth: service-account\n    serviceAccountKeyEnv: VERTEX_KEY", "auth: deployment-identity", ""},
		{"no auth", "auth: service-account\n    ", "", ".auth"},
		{"bad auth", "auth: service-account", "auth: adc", ".auth"},
		{"no reference", "    serviceAccountKeyEnv: VERTEX_KEY\n", "", ".serviceAccountKeyEnv"},
		{"both inputs", "auth: service-account", "auth: deployment-identity", ".serviceAccountKeyEnv"},
		{"empty reference in deployment mode", "auth: service-account\n    serviceAccountKeyEnv: VERTEX_KEY", `auth: deployment-identity
    serviceAccountKeyEnv: ""`, ".serviceAccountKeyEnv"},
		{"inline key", "serviceAccountKeyEnv: VERTEX_KEY", "serviceAccountKey: synthetic-secret", "invalid YAML fields"},
		{"custom endpoint", "location: us-east5", "location: us-east5\n    baseURL: https://invalid.test", "baseURL"},
		{"general API key", "location: us-east5", "location: us-east5\n    apiKeyEnv: API_KEY", "apiKeyEnv"},
		{"Chat completion token option", "location: us-east5", "location: us-east5\n    useMaxCompletionTokens: true", ".useMaxCompletionTokens"},
		{"project path escape", "sample-project", "another%2fproject", ".project"},
		{"invalid DNS label", "us-east5", "us-east5.example", ".location"},
		{"model path escape", "claude-future-13@latest", "other/claude", ".primary.model"},
		{"fallback bad model", "    aliases:", "    fallback: [{provider: gcp, publisher: anthropic, model: 'claude?x=1'}]\n    aliases:", ".fallback[0].model"},
		{"direct fallback policy", "    aliases:", "    fallback: [{provider: gcp, publisher: anthropic, model: claude-opus-4-6, serverFallbacks: {allowDefault: true}}]\n    aliases:", ".fallback[0].serverFallbacks"},
		{"direct skills policy", "model: claude-future-13@latest}", "model: claude-future-13@latest, skills: {}}", ".primary.skills"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := ParseModelCatalog(strings.Replace(vertexCatalog, tc.old, tc.replacement, 1))
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				assert.NotContains(t, err.Error(), "synthetic-secret")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "claude-future-13@latest", file.Models["assistant-main"].Primary.Model)
			require.NoError(t, file.ValidateShape())
		})
	}
}

func TestVertexOperatorCatalog_ServingSettings(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"serveAllModels: true", "config: providers.gcp.serveAllModels is not supported for Vertex; list model targets instead"},
		{"serveAllModels: false", ""},
		{"modelBlocklist: [claude-future-13@latest]", "config: providers.gcp.modelBlocklist[0] conflicts with a listed target"},
		{"modelBlocklist: [claude-future-13@latest-other]", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			_, err := ParseModelCatalog(strings.Replace(vertexCatalog, "    type: vertex\n", "    type: vertex\n    "+tc.field+"\n", 1))
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.want)
		})
	}
}

func TestVertexOperatorCatalog_BlocklistMatchesListedSpellingOnly(t *testing.T) {
	document := strings.Replace(vertexCatalog, "claude-future-13@latest", "claude-sonnet-4-5", 1)
	for _, tc := range []struct {
		id      string
		blocked bool
	}{
		{id: "claude-sonnet-4-5", blocked: true},
		{id: "claude-sonnet-4-5@20250929"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			raw := strings.Replace(document, "    type: vertex\n", "    type: vertex\n    modelBlocklist: ["+tc.id+"]\n", 1)
			_, err := ParseModelCatalog(raw)
			if tc.blocked {
				require.ErrorContains(t, err, "modelBlocklist[0] conflicts with a listed target")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestOperatorCatalog_RejectsPublisherOnOtherProviders(t *testing.T) {
	for _, publisher := range []string{"anthropic", `""`, "null"} {
		t.Run(publisher, func(t *testing.T) {
			for _, target := range []string{"primary", "fallback[0]"} {
				document := minimalConfigYAML
				if target == "primary" {
					document = strings.Replace(document, "    primary:\n", "    primary:\n      publisher: "+publisher+"\n", 1)
				} else {
					document += "\n    fallback: [{provider: anthropic-primary, model: backup, publisher: " + publisher + "}]\n"
				}
				_, err := ParseModelCatalog(document)
				require.ErrorContains(t, err, "."+target+".publisher")
			}
		})
	}
}

func TestVertexOperatorCatalog_Resolve(t *testing.T) {
	file, err := ParseModelCatalog(vertexCatalog)
	require.NoError(t, err)
	for _, tc := range []struct{ name, key, want string }{
		{"key parsed later by SDK", `{"type":"service_account"}`, ""},
		{"canonical endpoint", `{"token_uri":"https://oauth2.googleapis.com/token"}`, ""},
		{"other endpoint", `{"token_uri":"https://invalid.test/synthetic-secret"}`, "Google OAuth token endpoint"},
		{"query", `{"token_uri":"https://oauth2.googleapis.com/token?a=b"}`, "Google OAuth token endpoint"},
		{"null endpoint", `{"token_uri":null}`, "Google OAuth token endpoint"},
		{"malformed", `synthetic-secret`, "service-account JSON"},
		{"missing", "", "non-empty bounded"},
		{"too large", strings.Repeat(" ", MaxModelCatalogBytes) + "{}", "non-empty bounded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolved, err := file.ResolveProviderSecrets(func(ref string) (string, bool) {
				assert.Equal(t, "VERTEX_KEY", ref)
				return tc.key, tc.key != ""
			})
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				assert.NotContains(t, err.Error(), "synthetic-secret")
				assert.Nil(t, resolved)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "sample-project", resolved["gcp"].Vertex.Project)
			assert.Equal(t, tc.key, resolved["gcp"].Vertex.ServiceAccountKey)
		})
	}

	deployment := file.Providers["gcp"]
	deployment.Auth, deployment.ServiceAccountKeyEnv = VertexDeploymentIdentity, nil
	file.Providers["gcp"] = deployment
	resolved, err := file.ResolveProviderSecrets(func(ref string) (string, bool) {
		t.Errorf("deployment identity unexpectedly read %s", ref)
		return "", false
	})
	require.NoError(t, err)
	assert.Equal(t, VertexDeploymentIdentity, resolved["gcp"].Vertex.Auth)
	assert.Empty(t, resolved["gcp"].Vertex.ServiceAccountKey)
}

func TestResolveProviderSecrets_OnlyKnownKeyTypes(t *testing.T) {
	for _, providerType := range []string{"anthropic", "openai", "openai-compatible", "unknown"} {
		t.Run(providerType, func(t *testing.T) {
			file := File{Providers: map[string]Provider{"account": {Type: providerType}}}
			_, err := file.ResolveProviderSecrets(func(string) (string, bool) { t.Error("no secret should be read"); return "", false })
			require.Error(t, err)
			file.Providers["account"] = Provider{Type: providerType, APIKeyEnv: "MISSING_KEY"}
			_, err = file.ResolveProviderSecrets(func(string) (string, bool) { return "", false })
			if providerType == "unknown" {
				require.ErrorContains(t, err, "type is unsupported")
			} else {
				require.ErrorContains(t, err, "unset or empty")
			}
		})
	}
}
