package stackcatalog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

const (
	profileARN     = "arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/team-profile"
	bedrockPair    = `{"accessKeyId":"bedrock-access-old","secretAccessKey":"bedrock-secret-old"}`
	bedrockSession = `{"accessKeyId":"bedrock-access-new","secretAccessKey":"bedrock-secret-new","sessionToken":"bedrock-session-new"}`
)

func TestParseBedrockCredentials(t *testing.T) {
	pair, err := ParseBedrockCredentials(bedrockPair)
	require.NoError(t, err)
	assert.Equal(t, "bedrock-access-old", pair.AccessKeyID)
	assert.Equal(t, "bedrock-secret-old", pair.SecretAccessKey)
	assert.Empty(t, pair.SessionToken)

	session, err := ParseBedrockCredentials(`{"accessKeyId":" fake+key ","secretAccessKey":"a+b= /","sessionToken":"kéy/+ with spacing"}`)
	require.NoError(t, err)
	assert.Equal(t, " fake+key ", session.AccessKeyID)
	assert.Equal(t, "a+b= /", session.SecretAccessKey)
	assert.Equal(t, "kéy/+ with spacing", session.SessionToken)

	padded := resource.RawSecureValue(bedrockPair + strings.Repeat(" ", maxSecureValueBytes-len(bedrockPair)))
	_, err = ParseBedrockCredentials(padded)
	require.NoError(t, err)
	_, err = ParseBedrockCredentials(padded + " ")
	require.ErrorContains(t, err, "Grafana secure value size limit")
	for _, tc := range []struct{ name, raw string }{
		{"empty", ""}, {"bearer", `"secret-sentinel"`}, {"null", "null"}, {"array", "[]"}, {"invalid JSON", `{"secret-sentinel`},
		{"missing", `{"accessKeyId":"secret-sentinel"}`}, {"wrong type", `{"accessKeyId":"secret-sentinel","secretAccessKey":42}`},
		{"blank pair", `{"accessKeyId":"secret-sentinel","secretAccessKey":"   "}`},
		{"blank token", `{"accessKeyId":"a","secretAccessKey":"secret-sentinel","sessionToken":""}`},
		{"header control", `{"accessKeyId":"a","secretAccessKey":"secret-sentinel","sessionToken":"bad\r\nheader"}`},
		{"control in key", `{"accessKeyId":"a\u007f","secretAccessKey":"secret-sentinel"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBedrockCredentials(resource.RawSecureValue(tc.raw))
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret-sentinel")
		})
	}
}

func bedrockSpec() v1alpha1.Spec {
	return v1alpha1.Spec{
		Providers: map[string]v1alpha1.Provider{"aws": {Type: "bedrock", Region: new("us-east-2")}},
		Models: map[string]v1alpha1.Model{
			"assistant": {
				Name:     "Assistant",
				Primary:  v1alpha1.Target{Provider: "aws", Model: profileARN},
				Fallback: []v1alpha1.Target{{Provider: "aws", Model: "amazon.nova-lite-v1:0"}},
			},
		},
	}
}

func TestParse_Bedrock(t *testing.T) {
	blob, err := json.Marshal(bedrockSpec())
	require.NoError(t, err)
	assert.Contains(t, string(blob), `"type":"bedrock","region":"us-east-2"`)
	var spec v1alpha1.Spec
	require.NoError(t, json.Unmarshal(blob, &spec))
	file, err := Parse(spec, []string{"aws"}, outbound.CustomEndpoints{})
	require.NoError(t, err)
	assert.Equal(t, "us-east-2", file.Providers["aws"].Region)
	assert.Equal(t, profileARN, file.Models["assistant"].Primary.Model)
	assert.False(t, file.AllowsStackUnlistedModel("aws", "", "amazon.nova-lite-v1:0"))

	provider := spec.Providers["aws"]
	provider.ServeAllModels = new(false)
	provider.ModelBlocklist = []string{}
	spec.Providers["aws"] = provider
	clear(spec.Models)
	_, err = Parse(spec, []string{"aws"}, outbound.CustomEndpoints{})
	require.NoError(t, err)
}

func TestParse_BedrockBlockKey(t *testing.T) {
	const id = "amazon.nova-lite-v1:0"
	const foundation = "arn:aws:bedrock:us-east-2::foundation-model/" + id
	const profile = "arn:aws:bedrock:us-east-2:123456789012:inference-profile/" + id
	const application = "arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/" + id
	spec := bedrockSpec()
	clear(spec.Models)
	provider := spec.Providers["aws"]
	provider.ServeAllModels = new(true)
	provider.ModelBlocklist = []string{id}
	spec.Providers["aws"] = provider
	second := provider
	second.ModelBlocklist = nil
	spec.Providers["other"] = second
	keys := []string{"aws", "other"}
	file, err := Parse(spec, keys, outbound.CustomEndpoints{})
	require.NoError(t, err)
	for _, v := range []string{id, foundation, profile, application} {
		assert.False(t, file.AllowsStackUnlistedModel("aws", "", v))
		assert.False(t, file.AllowsUnlistedModel("other", v))
		assert.True(t, file.AllowsStackUnlistedModel("other", "", v))
	}
	for _, v := range []string{"Amazon.nova-lite-v1:0", id + "-plus", "us." + id} {
		assert.True(t, file.AllowsStackUnlistedModel("aws", "", v))
	}
	provider.ModelBlocklist = []string{foundation, id}
	spec.Providers["aws"] = provider
	_, err = Parse(spec, keys, outbound.CustomEndpoints{})
	require.ErrorContains(t, err, "modelBlocklist[1] repeats")
	provider.ServeAllModels = new(false)
	provider.ModelBlocklist = []string{application}
	spec.Providers["aws"] = provider
	m := v1alpha1.Model{Name: "Listed", Primary: v1alpha1.Target{Provider: "other", Model: id}, Fallback: []v1alpha1.Target{{Provider: "aws", Model: id}}}
	spec.Models["listed"] = m
	_, err = Parse(spec, keys, outbound.CustomEndpoints{})
	require.ErrorContains(t, err, "modelBlocklist[0] conflicts with a listed target")
	assert.NotContains(t, err.Error(), application)
	m.Fallback = nil
	spec.Models["listed"] = m
	_, err = Parse(spec, keys, outbound.CustomEndpoints{})
	require.NoError(t, err)
	m.Primary.Provider = "aws"
	spec.Models["listed"] = m
	_, err = Parse(spec, keys, outbound.CustomEndpoints{})
	require.ErrorContains(t, err, "modelBlocklist[0] conflicts with a listed target")
}

func TestParse_BedrockRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(*v1alpha1.Provider)
		field string
	}{
		{"missing region", func(p *v1alpha1.Provider) { p.Region = nil }, "region"},
		{"invalid region", func(p *v1alpha1.Provider) { p.Region = new("us-east-2.invalid") }, "region"},
		{"native endpoint override", func(p *v1alpha1.Provider) { p.BaseURL = new("https://bedrock-runtime.us-east-2.amazonaws.com") }, "baseURL"},
		{"empty endpoint override", func(p *v1alpha1.Provider) { p.BaseURL = new("") }, "baseURL"},
		{"provider alias", func(p *v1alpha1.Provider) { p.ProviderName = new("") }, "providerName"},
		{"compatibility flag", func(p *v1alpha1.Provider) { p.SupportsStructuredOutputs = new(false) }, "supportsStructuredOutputs"},
		{"completion token flag true", func(p *v1alpha1.Provider) { p.UseMaxCompletionTokens = new(true) }, "useMaxCompletionTokens"},
		{"completion token flag false", func(p *v1alpha1.Provider) { p.UseMaxCompletionTokens = new(false) }, "useMaxCompletionTokens"},
		{"invalid blocklist ARN", func(p *v1alpha1.Provider) {
			p.ModelBlocklist = []string{"arn:aws:bedrock:us-east-2:123456789012:provisioned-model/abcd"}
		}, "modelBlocklist"},
		{"region on another provider", func(p *v1alpha1.Provider) { p.Type, p.Region = "openai", new("") }, "region"},
		{"region on Vertex", func(p *v1alpha1.Provider) { p.Type = "vertex" }, "region"},
		{"Vertex project on Bedrock", func(p *v1alpha1.Provider) { p.Project = new("saved-project") }, "project"},
		{"Vertex location on Bedrock", func(p *v1alpha1.Provider) { p.Location = new("global") }, "location"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := bedrockSpec()
			p := spec.Providers["aws"]
			tc.apply(&p)
			spec.Providers["aws"] = p
			_, err := Parse(spec, []string{"aws"}, outbound.CustomEndpoints{})
			require.ErrorContains(t, err, "providers.aws."+tc.field)
			assert.NotContains(t, err.Error(), "us-east-2.invalid")
			assert.NotContains(t, err.Error(), "amazonaws.com")
		})
	}
	for _, slot := range []string{"primary", "fallback[0]"} {
		t.Run(slot, func(t *testing.T) {
			spec := bedrockSpec()
			model := spec.Models["assistant"]
			if slot == "primary" {
				model.Primary.Model = "unsafe/path"
			} else {
				model.Fallback[0].Model = "unsafe/path"
			}
			spec.Models["assistant"] = model
			_, err := Parse(spec, []string{"aws"}, outbound.CustomEndpoints{})
			require.ErrorContains(t, err, "models.assistant."+slot+".model")
			assert.NotContains(t, err.Error(), "unsafe/path")
		})
	}
}
