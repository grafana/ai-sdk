package config

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedrockOperatorConfig(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fields  string
		model   string
		wantErr string
	}{
		{"regional ID", "    region: us-east-2\n", "us.anthropic.claude-sonnet-4-6", ""},
		{"sovereign partition", "    region: eusc-de-east-1\n", "amazon.nova-lite-v1:0", ""},
		{"opaque application profile", "    region: eu-west-1\n", "arn:aws:bedrock:eu-west-1:123456789012:application-inference-profile/opaque1234", ""},
		{"missing region", "", "amazon.nova-lite-v1:0", ".region"},
		{"invalid region", "    region: 'us-east-2.evil.invalid'\n", "amazon.nova-lite-v1:0", ".region"},
		{"wrong case", "    region: US-EAST-2\n", "amazon.nova-lite-v1:0", ".region"},
		{"forbidden endpoint", "    region: us-east-2\n    baseURL: https://private.invalid\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"forbidden blank key", "    region: us-east-2\n    apiKeyEnv: ''\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"forbidden false flag", "    region: us-east-2\n    supportsStructuredOutputs: false\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"foreign completion token setting", "    region: us-east-2\n    useMaxCompletionTokens: true\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"foreign completion token setting false", "    region: us-east-2\n    useMaxCompletionTokens: false\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"unlisted opt-in refused", "    region: us-east-2\n    serveAllModels: true\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"explicit serving false refused", "    region: us-east-2\n    serveAllModels: false\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"blocklist refused", "    region: us-east-2\n    modelBlocklist: ['amazon.nova-lite-v1:0']\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"empty blocklist refused", "    region: us-east-2\n    modelBlocklist: []\n", "amazon.nova-lite-v1:0", "only accept type and region"},
		{"prompt ARN refused", "    region: us-east-2\n", "arn:aws:bedrock:us-east-2:123456789012:prompt/ABCDEFGHIJ:1", ".model"},
		{"path refused", "    region: us-east-2\n", "amazon.nova-lite-v1:0/converse", ".model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog, err := ParseModelCatalog(fmt.Sprintf("providers:\n  aws:\n    type: bedrock\n%smodels:\n  general:\n    name: General\n    aliases: [assistant]\n    primary: {provider: aws, model: %q}\n", tc.fields, tc.model))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.NotContains(t, err.Error(), "private.invalid")
				assert.NotContains(t, err.Error(), "ABCDEFGHIJ")
				assert.NotContains(t, err.Error(), "evil.invalid")
				return
			}
			require.NoError(t, err)
			assert.ErrorContains(t, catalog.ValidateShape(), "only supported in the operator catalog")
			resolved, err := catalog.ResolveProviderSecrets(func(name string) (string, bool) {
				assert.Fail(t, "workload identity must not look up an API-key reference", "%q", name)
				return "", false
			})
			require.NoError(t, err)
			assert.Equal(t, ResolvedProvider{Type: "bedrock", Region: catalog.Providers["aws"].Region}, resolved["aws"])
		})
	}
}

func TestBedrockOperatorConfig_RejectsServingFieldsForYAMLDiscriminators(t *testing.T) {
	for _, fields := range []string{
		"type: !!binary YmVkcm9jaw==, serveAllModels: false",
		"!!binary dHlwZQ==: bedrock, modelBlocklist: []",
	} {
		_, err := ParseModelCatalog("providers:\n  aws: {" + fields + ", region: us-east-2}\nmodels:\n  assistant:\n    name: Assistant\n    primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}")
		require.ErrorContains(t, err, "only accept type and region")
	}
}

func TestBedrockOperatorConfig_RejectsCompatibleTokenFieldInTypedCatalog(t *testing.T) {
	file := File{
		Providers: map[string]Provider{"aws": {Type: "bedrock", Region: "us-east-2", UseMaxCompletionTokens: true}},
		Models:    map[string]Model{"assistant": {Name: "Assistant", Primary: Primary{Provider: "aws", Model: "amazon.nova-lite-v1:0"}}},
	}
	require.ErrorContains(t, file.Validate(), "providers.aws bedrock only accepts type and region")
}

func TestBedrockOperatorConfig_RejectsTypedServingPolicyBeforeCredentials(t *testing.T) {
	for _, tc := range []struct {
		name      string
		serve     bool
		blocklist []string
	}{
		{name: "unlisted", serve: true},
		{name: "blocked", blocklist: []string{"amazon.nova-lite-v1:0"}},
		{name: "empty blocklist", blocklist: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := File{
				Providers: map[string]Provider{"aws": {Type: "bedrock", Region: "us-east-2", ServeAllModels: tc.serve, ModelBlocklist: tc.blocklist}},
				Models:    map[string]Model{"assistant": {Name: "Assistant", Primary: Primary{Provider: "aws", Model: "amazon.nova-lite-v1:0"}}},
			}
			require.ErrorContains(t, file.Validate(), "only accepts type and region")
			_, err := file.ResolveProviderSecrets(func(name string) (string, bool) {
				assert.Fail(t, "must not look up credentials", "%q", name)
				return "", false
			})
			require.ErrorContains(t, err, "only accepts type and region")
			assert.False(t, file.AllowsUnlistedModel("aws", "amazon.nova-micro-v1:0"))
		})
	}
}

func TestBedrockOperatorConfig_DoesNotValidateExtensionSettings(t *testing.T) {
	extensions, err := ParseExtensions("providers:\n  config: {type: bedrock, baseURL: extension-owned}")
	require.NoError(t, err)
	assert.Equal(t, "extension-owned", extensions["providers"].Config["baseURL"])
}

func TestBedrockOperatorConfig_PreservesKeyProviderValidation(t *testing.T) {
	for _, kind := range []string{"anthropic", "openai", "openai-compatible"} {
		t.Run(kind, func(t *testing.T) {
			_, err := ParseModelCatalog(fmt.Sprintf("providers:\n  aws: {type: bedrock, region: us-east-2}\n  key: {type: %s, baseURL: 'https://example.invalid'}\nmodels:\n  assistant:\n    name: Assistant\n    primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}\n", kind))
			require.ErrorContains(t, err, "providers.key.apiKeyEnv is required")
		})
	}
}
