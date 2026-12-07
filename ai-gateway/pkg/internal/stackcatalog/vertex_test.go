package stackcatalog

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
)

func vertexSpec() v1alpha1.Spec {
	spec := testSpec()
	spec.Providers["anthropic"] = v1alpha1.Provider{Type: "vertex", Project: new("tenant-project"), Location: new("global")}
	model := spec.Models["balanced"]
	model.Primary.Publisher = new("anthropic")
	spec.Models["balanced"] = model
	return spec
}

func vertexInline(t *testing.T, email string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encoded, err := json.Marshal(vertexCredential{
		ClientEmail: email,
		PrivateKey:  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	})
	require.NoError(t, err)
	return string(encoded)
}

func TestValidator_VertexCredentials(t *testing.T) {
	const email = "vertex-rotation-sentinel@example.invalid"
	const oldName = "inline-vertex"
	const badKey = "vertex-private-key-sentinel"
	valid := vertexInline(t, email)
	var original map[string]any
	require.NoError(t, json.Unmarshal([]byte(valid), &original))
	with := func(name string, value any) string {
		t.Helper()
		var decoded map[string]any
		require.NoError(t, json.Unmarshal([]byte(valid), &decoded))
		decoded[name] = value
		body, err := json.Marshal(decoded)
		require.NoError(t, err)
		return string(body)
	}
	create := func(value string) resource.InlineSecureValue {
		return resource.InlineSecureValue{Create: resource.NewSecretValue(value)}
	}
	stored := catalog(vertexSpec(), resource.InlineSecureValues{"anthropic": named(oldName), "openai": named("inline-openai")})
	for _, tc := range []struct {
		name   string
		spec   v1alpha1.Spec
		old    *v1alpha1.ModelCatalog
		change *resource.InlineSecureValue
		want   string
	}{
		{name: "create", spec: vertexSpec(), change: new(create(valid))},
		{name: "rotate", spec: vertexSpec(), old: stored, change: new(create(valid))},
		{name: "rotate malformed JSON", spec: vertexSpec(), old: stored, change: new(create(badKey)), want: "secure.anthropic.create must contain a Vertex service-account credential"},
		{name: "rotate malformed RSA key", spec: vertexSpec(), old: stored, change: new(create(with("privateKey", badKey))), want: "secure.anthropic.create must contain a valid Vertex service-account key"},
		{name: "token URI", spec: vertexSpec(), old: stored, change: new(create(with("token_uri", "https://forbidden.invalid/"+badKey))), want: "secure.anthropic.create must contain a Vertex service-account credential"},
		{name: "injected credential source", spec: vertexSpec(), old: stored, change: new(create(with("credential_source", map[string]string{"file": badKey}))), want: "secure.anthropic.create must contain a Vertex service-account credential"},
		{name: "additive field", spec: vertexSpec(), old: stored, change: new(create(with("futureLabel", badKey)))},
		{name: "retain by omission", spec: vertexSpec(), old: stored},
		{name: "retain by same name", spec: vertexSpec(), old: stored, change: new(named(oldName))},
		{name: "retain wrong name", spec: vertexSpec(), old: stored, change: new(named("inline-openai")), want: "secure.anthropic must not reference a secret by name"},
		{name: "keep key omitted when switching to Vertex", spec: vertexSpec(), old: storedCatalog(), want: "secure.anthropic.create is required"},
		{name: "keep key by name when switching to Vertex", spec: vertexSpec(), old: storedCatalog(), change: new(named("inline-anthropic")), want: "secure.anthropic.create is required"},
		{name: "rotate to Vertex", spec: vertexSpec(), old: storedCatalog(), change: new(create(valid))},
		{name: "keep key omitted when leaving Vertex", spec: testSpec(), old: stored, want: "secure.anthropic.create is required"},
		{name: "keep key by name when leaving Vertex", spec: testSpec(), old: stored, change: new(named(oldName)), want: "secure.anthropic.create is required"},
		{name: "rotate away from Vertex", spec: testSpec(), old: stored, change: new(created())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secure := make(resource.InlineSecureValues)
			request := &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: catalog(tc.spec, secure)}
			if tc.old == nil {
				secure["openai"] = created()
			} else {
				request.Action, request.OldObject = resource.AdmissionActionUpdate, tc.old
			}
			if tc.change != nil {
				secure["anthropic"] = *tc.change
			}
			err := Validator{}.Validate(t.Context(), request)
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				assert.True(t, apierrors.IsBadRequest(err))
				assert.NotContains(t, err.Error(), badKey)
				assert.NotContains(t, err.Error(), email)
				return
			}
			require.NoError(t, err)
			if tc.change != nil && !tc.change.Create.IsZero() {
				inline := secure["anthropic"]
				assert.False(t, inline.Create.IsZero(), "admission must not consume the value sent to storage")
			}
		})
	}

	field := vertexSpec().Providers["anthropic"]
	credential, err := decodeVertexCredential(with("futureLabel", badKey))
	require.NoError(t, err)
	account, err := credential.account(config.Provider{Project: *field.Project, Location: *field.Location})
	require.NoError(t, err)
	assert.Equal(t, config.VertexServiceAccount, account.Auth)
	var sdkDoc map[string]string
	require.NoError(t, json.Unmarshal([]byte(account.ServiceAccountKey), &sdkDoc))
	assert.Len(t, sdkDoc, 4)
	assert.Equal(t, "service_account", sdkDoc["type"])
	assert.Equal(t, config.VertexTokenEndpoint, sdkDoc["token_uri"])
	assert.Equal(t, email, sdkDoc["client_email"])
	assert.True(t, sdkDoc["private_key"] == original["privateKey"], "expected the original key without extra SDK fields")
}

func TestParse_VertexShape(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*v1alpha1.Provider)
		want   string
	}{
		{name: "valid", mutate: func(*v1alpha1.Provider) {}},
		{name: "missing project", mutate: func(p *v1alpha1.Provider) { p.Project = nil }, want: ".project"},
		{name: "unsafe project", mutate: func(p *v1alpha1.Provider) { p.Project = new("test%2fpath") }, want: ".project"},
		{name: "invalid location", mutate: func(p *v1alpha1.Provider) { p.Location = new("region.invalid") }, want: ".location"},
		{name: "allowlisted endpoint still rejected", mutate: func(p *v1alpha1.Provider) { p.BaseURL = new("https://llm.example.com/v1/team") }, want: ".baseURL"},
		{name: "connection publisher", mutate: func(p *v1alpha1.Provider) { p.Publisher = new("anthropic") }, want: ".publisher belongs on the model target"},
		{name: "auth override", mutate: func(p *v1alpha1.Provider) { p.Auth = new("deployment-identity") }, want: ".auth"},
		{name: "credential reference", mutate: func(p *v1alpha1.Provider) { p.ServiceAccountKeyEnv = new("KEY") }, want: ".serviceAccountKeyEnv"},
		{name: "token endpoint override", mutate: func(p *v1alpha1.Provider) { p.TokenURI = new("https://other.invalid") }, want: ".tokenURI"},
		{name: "quota project override", mutate: func(p *v1alpha1.Provider) { p.QuotaProject = new("other") }, want: ".quotaProject"},
		{name: "compatibility option", mutate: func(p *v1alpha1.Provider) { p.SupportsStructuredOutputs = new(false) }, want: ".supportsStructuredOutputs"},
		{name: "compatible output limit", mutate: func(p *v1alpha1.Provider) { p.UseMaxCompletionTokens = new(true) }, want: ".useMaxCompletionTokens"},
		{name: "explicit false compatible output limit", mutate: func(p *v1alpha1.Provider) { p.UseMaxCompletionTokens = new(false) }, want: ".useMaxCompletionTokens"},
		{name: "non-Vertex project", mutate: func(p *v1alpha1.Provider) { p.Type = "anthropic" }, want: ".project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := vertexSpec()
			provider := spec.Providers["anthropic"]
			tc.mutate(&provider)
			spec.Providers["anthropic"] = provider
			_, err := Parse(spec, []string{"anthropic", "openai"}, testEndpoints(t))
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestParse_VertexRejectsDirectAnthropicGrants(t *testing.T) {
	for _, tc := range []struct {
		field string
		apply func(*v1alpha1.Target)
	}{
		{"skills", func(target *v1alpha1.Target) {
			target.Skills = &v1alpha1.SkillsPolicy{Allow: []v1alpha1.AllowedSkill{{Type: "anthropic", SkillId: "pptx"}}}
		}},
		{"serverFallbacks", func(target *v1alpha1.Target) {
			target.ServerFallbacks = &v1alpha1.ServerFallbacks{Models: []string{"claude-sonnet-4-6"}}
		}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			spec := vertexSpec()
			route := spec.Models["balanced"]
			tc.apply(&route.Primary)
			spec.Models["balanced"] = route
			_, err := Parse(spec, testKeys, testEndpoints(t))
			require.ErrorContains(t, err, ".primary."+tc.field+" is only supported for anthropic")
		})
	}
}

func TestParse_VertexPublisherDoesNotAliasTheResource(t *testing.T) {
	spec := vertexSpec()
	parsed, err := Parse(spec, testKeys, testEndpoints(t))
	require.NoError(t, err)
	*spec.Models["balanced"].Primary.Publisher = "google"
	assert.Equal(t, config.VertexPublisherAnthropic, parsed.Models["balanced"].Primary.VertexPublisher())
}

func TestParse_RejectsUnqualifiedOrUnsupportedVertexBlocks(t *testing.T) {
	for _, id := range []string{"claude-unsupported", "google/gemini-3", "Anthropic/claude", "anthropic/", "anthropic/model/extra"} {
		spec := vertexSpec()
		p := spec.Providers["anthropic"]
		p.ModelBlocklist = []string{id}
		spec.Providers["anthropic"] = p
		_, err := Parse(spec, testKeys, testEndpoints(t))
		require.ErrorContains(t, err, "providers.anthropic.modelBlocklist[0]")
		assert.NotContains(t, err.Error(), id)
	}
}

func TestParse_VertexQualifiedSelectorBound(t *testing.T) {
	spec := vertexSpec()
	const publisher = config.VertexPublisherAnthropic
	instance := strings.Repeat("a", 63)
	spec.Providers[instance] = v1alpha1.Provider{Type: "vertex", Project: new("tenant-project"), Location: new("global"), ServeAllModels: new(true)}
	parsed, err := Parse(spec, append(slices.Clone(testKeys), instance), testEndpoints(t))
	require.NoError(t, err)
	model := strings.Repeat("m", config.MaxPublicIDBytes-len(instance)-len(publisher)-2)
	assert.True(t, parsed.AllowsStackUnlistedModel(instance, publisher, model))
	assert.False(t, parsed.AllowsStackUnlistedModel(instance, publisher, model+"m"))
}

func TestParse_VertexBlocklistDistinguishesLiteralVersions(t *testing.T) {
	const bare = "claude-fixture-future"
	const latest = bare + "@latest"
	for _, tc := range []struct{ blocked, allowed string }{
		{blocked: bare, allowed: latest},
		{blocked: latest, allowed: bare},
	} {
		t.Run(tc.blocked, func(t *testing.T) {
			spec := vertexSpec()
			provider := spec.Providers["anthropic"]
			provider.ServeAllModels = new(true)
			provider.ModelBlocklist = []string{"anthropic/" + tc.blocked}
			spec.Providers["anthropic"] = provider
			route := spec.Models["balanced"]
			route.Primary.Model = tc.allowed
			spec.Models["balanced"] = route

			parsed, err := Parse(spec, testKeys, testEndpoints(t))
			require.NoError(t, err)
			assert.False(t, parsed.AllowsStackUnlistedModel("anthropic", config.VertexPublisherAnthropic, tc.blocked))
			assert.True(t, parsed.AllowsStackUnlistedModel("anthropic", config.VertexPublisherAnthropic, tc.allowed))

			route.Primary.Model = tc.blocked
			spec.Models["balanced"] = route
			_, err = Parse(spec, testKeys, testEndpoints(t))
			require.ErrorContains(t, err, "providers.anthropic.modelBlocklist[0] conflicts with a listed target")
		})
	}
}

func TestParse_VertexBlocklist(t *testing.T) {
	const friendly, pinned = "claude-sonnet-4-5", "claude-sonnet-4-5@20250929"
	spec := vertexSpec()
	primary := spec.Models["balanced"]
	primary.Primary.Model = friendly
	spec.Models["balanced"] = primary
	provider := spec.Providers["anthropic"]
	provider.ServeAllModels = new(false)
	provider.ModelBlocklist = []string{"anthropic/" + pinned}
	spec.Providers["anthropic"] = provider
	_, err := Parse(spec, []string{"anthropic", "openai"}, testEndpoints(t))
	require.ErrorContains(t, err, "providers.anthropic.modelBlocklist[0] conflicts with a listed target")
	primary.Primary, primary.Fallback = primary.Fallback[0], []v1alpha1.Target{primary.Primary}
	spec.Models["balanced"] = primary
	_, err = Parse(spec, []string{"anthropic", "openai"}, testEndpoints(t))
	require.ErrorContains(t, err, "providers.anthropic.modelBlocklist[0] conflicts with a listed target")
	spec.Models = map[string]v1alpha1.Model{}
	provider.ServeAllModels = new(true)
	spec.Providers["anthropic"] = provider
	spec.Providers["other"] = v1alpha1.Provider{Type: "vertex", Project: new("other-project"), Location: new("global"), ServeAllModels: new(true)}
	spec.Providers["openai"] = v1alpha1.Provider{Type: "openai", ServeAllModels: new(true), ModelBlocklist: []string{pinned}}
	parsed, err := Parse(spec, []string{"anthropic", "openai", "other"}, testEndpoints(t))
	require.NoError(t, err)
	publisher := config.VertexPublisherAnthropic
	assert.False(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, friendly))
	assert.False(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, pinned))
	assert.False(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, "with/slash"))
	assert.True(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, "Claude-sonnet-4-5"))
	assert.True(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, "claude-sonnet-4-5@20250505"))
	assert.True(t, parsed.AllowsStackUnlistedModel("anthropic", publisher, "claude-sonnet-4-5@20250929-plus"))
	assert.True(t, parsed.AllowsStackUnlistedModel("other", publisher, friendly))
	assert.False(t, parsed.AllowsStackUnlistedModel("other", "", friendly))
	assert.False(t, parsed.AllowsStackUnlistedModel("other", "google", friendly))
	assert.True(t, parsed.AllowsStackUnlistedModel("openai", "", friendly))
	assert.False(t, parsed.AllowsStackUnlistedModel("openai", publisher, friendly))
}
