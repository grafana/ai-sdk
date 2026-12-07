package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
)

const savedProfile = "arn:aws:bedrock:us-east-2:123456789012:inference-profile/us.anthropic.claude-sonnet-4-6"

func savedBedrockCatalog(region, access, session string) StackCatalog {
	fields := map[string]string{"accessKeyId": access, "secretAccessKey": "saved-secret-" + access}
	if session != "" {
		fields["sessionToken"] = session
	}
	raw, _ := json.Marshal(fields)
	return StackCatalog{
		Name: "team",
		Spec: v1alpha1.Spec{
			Providers: map[string]v1alpha1.Provider{"aws": {Type: "bedrock", Region: &region}},
			Models: map[string]v1alpha1.Model{"balanced": {
				Name: "Balanced", Aliases: []string{"assistant"}, Primary: v1alpha1.Target{Provider: "aws", Model: savedProfile},
			}},
		},
		Keys: resource.DecryptedSecureValues{"aws": resource.NewSecretValue(string(raw))},
	}
}

func TestSelectStackCatalog_SavedBedrockSignsOnlyItsSelectedAccount(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "ambient-access")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient-secret")
	t.Setenv("AWS_SESSION_TOKEN", "ambient-session")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "ambient-bearer")
	t.Setenv("AWS_REGION", "us-west-2")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	a := savedBedrockCatalog("us-east-2", "saved-access-a", "saved-session-a")
	b := savedBedrockCatalog("eu-west-1", "saved-access-b", "")
	rotated := savedBedrockCatalog("us-east-2", "saved-access-rotated", "")
	var mu sync.Mutex
	seen := make(map[string]int)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "https", r.URL.Scheme)
		assert.Equal(t, "/model/arn%3Aaws%3Abedrock%3Aus-east-2%3A123456789012%3Ainference-profile%2Fus.anthropic.claude-sonnet-4-6/converse", r.URL.EscapedPath())
		auth := r.Header.Get("Authorization")
		assert.Regexp(t, `^AWS4-HMAC-SHA256 Credential=saved-access-(a|b|rotated)/\d{8}/[a-z0-9-]+/bedrock/aws4_request,`, auth)
		for _, tc := range []struct{ access, region, token string }{
			{"saved-access-a", "us-east-2", "saved-session-a"},
			{"saved-access-b", "eu-west-1", ""},
			{"saved-access-rotated", "us-east-2", ""},
		} {
			if strings.Contains(auth, "Credential="+tc.access+"/") {
				assert.Equal(t, "bedrock-runtime."+tc.region+".amazonaws.com", r.URL.Host)
				assert.Contains(t, auth, "/"+tc.region+"/bedrock/aws4_request,")
				assert.Equal(t, tc.token, r.Header.Get("X-Amz-Security-Token"))
				mu.Lock()
				seen[tc.access]++
				mu.Unlock()
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"output":{"message":{"role":"assistant","content":[{"text":"saved ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":2,"outputTokens":2,"totalTokens":4}}`))}, nil
	})}
	opts := StackCatalogOptions{Client: client}
	call := func(stack StackCatalog) error {
		sel, err := SelectStackCatalog(t.Context(), stack, "assistant", stackGateway(`{"only":["bedrock"]}`), opts)
		if err != nil {
			return err
		}
		_, err = sel.Model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
		return err
	}
	errs := make(chan error, 2)
	go func() { errs <- call(a) }()
	go func() { errs <- call(b) }()
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	require.NoError(t, call(rotated))
	assert.Equal(t, map[string]int{"saved-access-a": 1, "saved-access-b": 1, "saved-access-rotated": 1}, seen)

	for _, value := range []resource.RawSecureValue{"", "malformed-secret"} {
		a.Keys["aws"] = value
		_, err := SelectStackCatalog(t.Context(), a, "assistant", nil, opts)
		require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
		assert.NotContains(t, err.Error(), "malformed-secret")
	}
	_, err := SelectStackCatalog(t.Context(), rotated, "aws/amazon.nova-lite-v1:0", nil, opts)
	require.ErrorIs(t, err, catalog.ErrUnknownModel)
	assert.Len(t, seen, 3)
}

func TestStackCatalog_BedrockToVertexFallbackUsesOwnedAccounts(t *testing.T) {
	const (
		access   = "mixed-saved-aws-access"
		session  = "mixed-saved-aws-session"
		issuer   = "mixed-saved-vertex@example.invalid"
		bearer   = "mixed-saved-vertex-bearer"
		vertexID = "claude-test-mixed"
	)
	stack := savedBedrockCatalog("us-east-2", access, session)
	vertex := savedVertexStack(t, issuer)
	stack.Spec.Providers["claude"], stack.Keys["claude"] = vertex.Spec.Providers["claude"], vertex.Keys["claude"]
	model := stack.Spec.Models["balanced"]
	model.Fallback = []v1alpha1.Target{{Provider: "claude", Publisher: new("anthropic"), Model: vertexID}}
	stack.Spec.Models["balanced"] = model

	var calls []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			defer func() { assert.NoError(t, r.Body.Close()) }()
		}
		calls = append(calls, r.URL.Host)
		switch r.URL.Host {
		case "bedrock-runtime.us-east-2.amazonaws.com":
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/model/arn%3Aaws%3Abedrock%3Aus-east-2%3A123456789012%3Ainference-profile%2Fus.anthropic.claude-sonnet-4-6/converse", r.URL.EscapedPath())
			assert.Regexp(t, `^AWS4-HMAC-SHA256 Credential=`+access+`/\d{8}/us-east-2/bedrock/aws4_request,`, r.Header.Get("Authorization"))
			assert.Equal(t, session, r.Header.Get("X-Amz-Security-Token"))
			return listingResponse(503, `{"__type":"ServiceUnavailableException","message":"capacity: `+access+` `+session+`"}`), nil
		case "oauth2.googleapis.com":
			assert.Equal(t, issuer, vertexTestOAuthIssuer(t, r))
			assert.Empty(t, r.Header.Get("X-Amz-Security-Token"))
			return listingResponse(200, `{"access_token":"`+bearer+`","token_type":"Bearer"}`), nil
		case "aiplatform.googleapis.com":
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/v1/projects/saved-project/locations/global/publishers/anthropic/models/"+vertexID+":rawPredict", r.URL.Path)
			assert.Equal(t, "Bearer "+bearer, r.Header.Get("Authorization"))
			assert.Empty(t, r.Header.Get("X-Amz-Security-Token"))
			resp := listingResponse(200, `{"id":"mixed","type":"message","role":"assistant","model":"`+vertexID+`","content":[{"type":"text","text":"vertex fallback"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			resp.Header = http.Header{"Content-Type": {"application/json"}}
			return resp, nil
		default:
			return nil, fmt.Errorf("unexpected test transport destination")
		}
	})}
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	_, err := SelectStackCatalog(ctx, stack, "assistant", stackGateway(`{"byok":{"vertex":[]}}`), StackCatalogOptions{Client: client})
	require.ErrorIs(t, err, execution.ErrUnsupportedGatewayControl)
	assert.Empty(t, calls)

	observed := newObservedRuntime(t, stackSelector(stack, client))
	wire, err := providerv4.New(observed.runtime)
	require.NoError(t, err)
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, providerv4.LanguageModelPath, strings.NewReader(`{"prompt":[{"role":"user","content":[{"type":"text","text":"hello"}]}],"maxOutputTokens":16}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(providerv4.HeaderModelID, "assistant")
	request.Header.Set(providerv4.HeaderSpecificationVersion, "4")
	request.Header.Set(providerv4.HeaderStreaming, "false")
	written := httptest.NewRecorder()
	wire.ServeHTTP(written, request)
	public := written.Body.String()
	require.Equal(t, http.StatusOK, written.Code, public)
	assert.Contains(t, public, "vertex fallback")
	assert.Equal(t, []string{"bedrock-runtime.us-east-2.amazonaws.com", "oauth2.googleapis.com", "aiplatform.googleapis.com"}, calls)
	views := responseOverviews(t, public)
	require.Len(t, views, 1)
	attempts := views[0].Attempts
	require.Len(t, attempts, 2)
	assert.Equal(t, "bedrock", attempts[0].Provider)
	assert.Equal(t, "aws", attempts[0].ProviderInstance)
	assert.Equal(t, savedProfile, attempts[0].ModelID)
	assert.Equal(t, fallback.AttemptFailed, attempts[0].Outcome)
	assert.Equal(t, "vertex", attempts[1].Provider)
	assert.Equal(t, "claude", attempts[1].ProviderInstance)
	assert.Equal(t, catalog.VertexPublisherAnthropic, attempts[1].Publisher)
	assert.Equal(t, vertexID, attempts[1].ModelID)
	assert.Equal(t, fallback.AttemptSelected, attempts[1].Outcome)
	for _, value := range []string{access, session, issuer, bearer} {
		assert.NotContains(t, public+observed.logs.String(), value)
	}
}

func TestStackCatalog_BedrockPreflightRefusesInvalidStoredConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(StackCatalog)
	}{
		{"invalid bundle", func(stack StackCatalog) { stack.Keys["aws"] = "invalid-saved-bundle" }},
		{"invalid bundle with unlisted opt-in", func(stack StackCatalog) {
			p := stack.Spec.Providers["aws"]
			p.ServeAllModels = new(true)
			stack.Spec.Providers["aws"] = p
			stack.Keys["aws"] = "invalid-saved-bundle"
		}},
		{"invalid opted-in blocklist", func(stack StackCatalog) {
			p := stack.Spec.Providers["aws"]
			p.ServeAllModels = new(true)
			p.ModelBlocklist = []string{"bad/model"}
			stack.Spec.Providers["aws"] = p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedBedrockCatalog("us-east-2", "saved-a", "")
			tc.mutate(stack)
			ctx := WithStackCatalog(callerContext(t, gatewayauth.CatalogAccounts), stack)
			calls := 0
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, fmt.Errorf("invalid stored catalog must not contact a provider")
			})
			opts := StackCatalogOptions{Client: &http.Client{Transport: transport}}
			for _, id := range []string{"assistant", "aws/amazon.nova-lite-v1:0"} {
				_, err := SelectStackCatalog(ctx, stack, id, nil, opts)
				require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
			}
			endpoints := outbound.CustomEndpoints{}
			_, err := NewStackCatalogLister(transport, endpoints).ListModels(ctx)
			require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
			checker := NewCatalogHealthChecker(transport, endpoints)
			_, err = checker.Check(ctx, "tenant", stack)
			require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
			_, err = checker.AvailableModels(ctx, "tenant", stack, "aws")
			require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
			assert.Zero(t, calls)
		})
	}
}

func TestSelectStackCatalog_BedrockQualifiedPolicyAndLiteralTarget(t *testing.T) {
	const blockedID = "us.vendor.blocked-v1:0"
	const blockedARN = "arn:aws:bedrock:us-east-2:123456789012:inference-profile/" + blockedID
	const sameLeaf = "arn:aws:bedrock:eu-west-1:012345678901:application-inference-profile/" + blockedID
	const candidate = "arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/opaque001"
	stack := savedBedrockCatalog("us-east-2", "dummy-qualified", "")
	p := stack.Spec.Providers["aws"]
	p.ServeAllModels = new(true)
	p.ModelBlocklist = []string{blockedARN}
	stack.Spec.Providers["aws"] = p
	m := stack.Spec.Models["balanced"]
	m.Aliases = append(m.Aliases, "aws/"+blockedID)
	stack.Spec.Models["balanced"] = m

	var calls []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		calls = append(calls, r.URL.EscapedPath())
		assert.Equal(t, "bedrock-runtime.us-east-2.amazonaws.com", r.URL.Host)
		assert.True(t, strings.Contains(r.Header.Get("Authorization"), "Credential=dummy-qualified/"), "wrong account")
		return bedrockReply(200, `{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`), nil
	})}
	call := func(selector string) {
		t.Helper()
		sel, err := SelectStackCatalog(t.Context(), stack, selector, nil, StackCatalogOptions{Client: client})
		require.NoError(t, err)
		_, err = sel.Model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
		require.NoError(t, err)
	}
	call("aws/" + blockedID) // The exact alias resolves to the configured, unblocked target.
	call("aws/" + candidate)
	assert.Equal(t, []string{
		"/model/arn%3Aaws%3Abedrock%3Aus-east-2%3A123456789012%3Ainference-profile%2Fus.anthropic.claude-sonnet-4-6/converse",
		"/model/arn%3Aaws%3Abedrock%3Aus-east-2%3A123456789012%3Aapplication-inference-profile%2Fopaque001/converse",
	}, calls)
	m.Aliases = []string{"assistant"}
	stack.Spec.Models["balanced"] = m
	for _, target := range []string{blockedID, blockedARN, sameLeaf, "org/model", "arn:aws:bedrock:us-east-2:123456789012:provisioned-model/no"} {
		_, err := SelectStackCatalog(t.Context(), stack, "aws/"+target, nil, StackCatalogOptions{Client: client})
		require.ErrorIs(t, err, catalog.ErrUnknownModel)
	}
	_, err := SelectStackCatalog(t.Context(), stack, "assistant", stackGateway(fmt.Sprintf(`{"models":[%q]}`, "aws/"+blockedARN)), StackCatalogOptions{Client: client})
	require.ErrorIs(t, err, execution.ErrUnknownFallbackModel)
	assert.Len(t, calls, 2)
}

func TestStackCatalogLister_SavedBedrockRequiresOptInAndVerifiedCaller(t *testing.T) {
	for _, tc := range []struct {
		name    string
		optIn   bool
		checked bool
	}{
		{name: "verified listed-only", checked: true},
		{name: "unverified opted-in", optIn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedBedrockCatalog("us-east-2", "saved-a", "")
			p := stack.Spec.Providers["aws"]
			p.ServeAllModels = new(tc.optIn)
			stack.Spec.Providers["aws"] = p
			ctx := t.Context()
			if tc.checked {
				ctx = callerContext(t, gatewayauth.CatalogAccounts)
			}
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("ineligible listing contacted AWS")
				return nil, fmt.Errorf("unexpected probe")
			})
			models, err := NewStackCatalogLister(transport, outbound.CustomEndpoints{}).ListModels(WithStackCatalog(ctx, stack))
			require.NoError(t, err)
			require.Len(t, models, 1)
			assert.Equal(t, []string{"assistant"}, models[0].Aliases)
			assert.Equal(t, catalog.ConfiguredCandidate{ProviderInstance: "aws", Provider: "bedrock", ModelID: savedProfile}, models[0].Candidates[0])
		})
	}
}
