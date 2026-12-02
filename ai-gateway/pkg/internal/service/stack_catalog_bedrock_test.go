package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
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
		sel, err := SelectStackCatalog(stack, "assistant", stackGateway(`{"only":["bedrock"]}`), opts)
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
		_, err := SelectStackCatalog(a, "assistant", nil, opts)
		require.ErrorIs(t, err, execution.ErrCatalogConfiguration)
		assert.NotContains(t, err.Error(), "malformed-secret")
	}
	_, err := SelectStackCatalog(rotated, "aws/amazon.nova-lite-v1:0", nil, opts)
	require.ErrorIs(t, err, catalog.ErrUnknownModel)
	assert.Len(t, seen, 3)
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
		sel, err := SelectStackCatalog(stack, selector, nil, StackCatalogOptions{Client: client})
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
	for _, target := range []string{blockedARN, sameLeaf, "org/model", "arn:aws:bedrock:us-east-2:123456789012:provisioned-model/no"} {
		_, err := SelectStackCatalog(stack, "aws/"+target, nil, StackCatalogOptions{Client: client})
		require.ErrorIs(t, err, catalog.ErrUnknownModel)
	}
	_, err := SelectStackCatalog(stack, "assistant", stackGateway(fmt.Sprintf(`{"models":[%q]}`, "aws/"+blockedARN)), StackCatalogOptions{Client: client})
	require.ErrorIs(t, err, execution.ErrUnknownFallbackModel)
	assert.Len(t, calls, 2)
}

func TestStackCatalogLister_SavedBedrockListedOnly(t *testing.T) {
	stack := savedBedrockCatalog("us-east-2", "saved-a", "")
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("listed-only discovery contacted AWS")
		return nil, fmt.Errorf("unexpected probe")
	})
	models, err := NewStackCatalogLister(transport, outbound.CustomEndpoints{}).ListModels(WithStackCatalog(t.Context(), stack))
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, []string{"assistant"}, models[0].Aliases)
	assert.Equal(t, catalog.ConfiguredCandidate{ProviderInstance: "aws", Provider: "bedrock", ModelID: savedProfile}, models[0].Candidates[0])
}
