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

func TestCatalogHealthChecker_SavedBedrockHasNoListingProbe(t *testing.T) {
	stack := savedBedrockCatalog("us-east-2", "saved-a", "")
	fallback := stack.Spec.Models["balanced"]
	fallback.Fallback = []v1alpha1.Target{{Provider: "aws", Model: "amazon.nova-lite-v1:0"}}
	stack.Spec.Models["balanced"] = fallback
	var calls []string
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Host)
		if r.URL.Host != "api.openai.com" {
			return nil, fmt.Errorf("unexpected probe")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"gpt-5"}]}`))}, nil
	})
	checker := NewCatalogHealthChecker(transport, outbound.CustomEndpoints{})
	listing, err := checker.AvailableModels(t.Context(), "tenant", stack, "aws")
	require.NoError(t, err)
	assert.Equal(t, CatalogProviderModels{Status: ListingNotChecked, ModelIDs: []string{}}, listing)
	assert.Empty(t, calls)
	stack.Spec.Providers["gpt"] = v1alpha1.Provider{Type: "openai"}
	stack.Keys["gpt"] = "saved-gpt-key"
	health, err := checker.Check(t.Context(), "tenant", stack)
	require.NoError(t, err)
	assert.Equal(t, map[string]HealthStatus{"aws": HealthNotChecked, "gpt": HealthOK}, health.Providers)
	assert.Equal(t, ModelHealth{Primary: HealthNotChecked, Fallback: []HealthStatus{HealthNotChecked}}, health.Models["balanced"])
	assert.Equal(t, []string{"api.openai.com"}, calls)
	models, err := (NewStackCatalogLister(transport, outbound.CustomEndpoints{})).ListModels(WithStackCatalog(t.Context(), stack))
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, []string{"assistant"}, models[0].Aliases)
	assert.Equal(t, catalog.ConfiguredCandidate{ProviderInstance: "aws", Provider: "bedrock", ModelID: savedProfile}, models[0].Candidates[0])
	assert.Equal(t, []string{"api.openai.com"}, calls)
}
