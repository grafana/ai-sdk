package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

const (
	fixtureFoundationID  = "amazon.nova-lite-v1:0"
	fixtureFoundationARN = "arn:aws:bedrock:us-east-2::foundation-model/" + fixtureFoundationID
	fixtureFoundation    = `{"modelSummaries":[{"modelId":"` + fixtureFoundationID + `","modelArn":"` + fixtureFoundationARN + `"}]}`
	fixtureProfile       = `{"inferenceProfileSummaries":[{"inferenceProfileId":"us.anthropic.claude-sonnet-4-6","inferenceProfileArn":"` + savedProfile + `","models":[{"modelArn":"destination-ignored"}]}]}`
	fixtureEmptyModel    = `{"modelSummaries":[]}`
	fixtureEmptyProfile  = `{"inferenceProfileSummaries":[]}`
)

func bedrockReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBedrockInventory_SignsExactRequestsForTwoTenants(t *testing.T) {
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t.Setenv("AWS_ACCESS_KEY_ID", "ambient-only")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient-secret-only")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "ambient-bearer-only")
	type account struct{ namespace, region, access, token string }
	a := account{"team-a", "us-east-2", "fixture-a", "token-a+/="}
	b := account{"team-b", "cn-north-1", "fixture-b", ""}
	var mu sync.Mutex
	calls := map[string]int{}
	checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		account, suffix := a, "amazonaws.com"
		if r.URL.Host == "bedrock.cn-north-1.amazonaws.com.cn" {
			account, suffix = b, "amazonaws.com.cn"
		}
		i := calls[account.namespace]
		calls[account.namespace]++
		paths := []string{"/foundation-models", "/inference-profiles", "/inference-profiles"}
		queries := []string{"byOutputModality=TEXT", "maxResults=100", "maxResults=100&nextToken=A%2B%2F%3D%25"}
		if i >= len(paths) {
			t.Error("unexpected additional AWS request")
			return bedrockReply(500, ""), nil
		}
		host := "bedrock." + account.region + "." + suffix
		assert.Equal(t, host, r.URL.Host)
		assert.Equal(t, "https", r.URL.Scheme)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Nil(t, r.Body)
		assert.Equal(t, paths[i], r.URL.EscapedPath())
		assert.Equal(t, queries[i], r.URL.RawQuery)
		assert.True(t, r.Header.Get("X-Amz-Security-Token") == account.token, "wrong session token")
		assert.True(t, verifyBedrockListingSignature(r, host, paths[i], queries[i], account.region, account.access, account.token), "signature did not match known header, query and credential scope")
		switch i {
		case 0:
			return bedrockReply(200, fixtureFoundation), nil
		case 1:
			return bedrockReply(200, `{"inferenceProfileSummaries":[],"nextToken":"A+/=%"}`), nil
		default:
			id := account.namespace + "-application"
			return bedrockReply(200, `{"inferenceProfileSummaries":[{"inferenceProfileId":"`+id+`","inferenceProfileArn":"arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/`+id+`"}]}`), nil
		}
	}), outbound.CustomEndpoints{})
	checker.now = func() time.Time { return clock }
	var group sync.WaitGroup
	for _, account := range []account{a, b} {
		group.Go(func() {
			stack := savedBedrockCatalog(account.region, account.access, account.token)
			result, err := checker.AvailableModels(t.Context(), account.namespace, stack, "aws")
			if assert.NoError(t, err) && assert.Equal(t, ListingOK, result.Status) {
				assert.Len(t, result.ModelIDs, 4)
				assert.Contains(t, result.ModelIDs, account.namespace+"-application")
			}
		})
	}
	group.Wait()
	assert.Equal(t, map[string]int{"team-a": 3, "team-b": 3}, calls)
}

func verifyBedrockListingSignature(r *http.Request, host, path, query, region, access, token string) bool {
	const payload = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	const date, stamp = "20260102", "20260102T030405Z"
	headers := "accept:application/json\nhost:" + host + "\nx-amz-content-sha256:" + payload + "\nx-amz-date:" + stamp + "\n"
	signed := "accept;host;x-amz-content-sha256;x-amz-date"
	if token != "" {
		headers += "x-amz-security-token:" + token + "\n"
		signed += ";x-amz-security-token"
	}
	canonical := strings.Join([]string{"GET", path, query, headers, signed, payload}, "\n")
	hash := sha256.Sum256([]byte(canonical))
	scope := strings.Join([]string{date, region, "bedrock", "aws4_request"}, "/")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, hex.EncodeToString(hash[:])}, "\n")
	hashWith := func(key []byte, value string) []byte {
		h := hmac.New(sha256.New, key)
		_, _ = h.Write([]byte(value))
		return h.Sum(nil)
	}
	key := []byte("AWS4saved-secret-" + access)
	for _, part := range []string{date, region, "bedrock", "aws4_request"} {
		key = hashWith(key, part)
	}
	return r.Header.Get("X-Amz-Date") == stamp && r.Header.Get("X-Amz-Content-Sha256") == payload &&
		r.Header.Get("Authorization") == "AWS4-HMAC-SHA256 Credential="+access+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(hashWith(key, toSign))
}

func TestMixedCatalog_BedrockAndVertexListingKeepDistinctEvidence(t *testing.T) {
	const issuer, bearer = "mixed-listing@example.invalid", "mixed-listing-bearer"
	const access, session = "mixed-access-key", "mixed-session-token"
	const vertexID = "claude-sonnet-4-6"
	stack := savedBedrockCatalog("us-east-2", access, session)
	vertex := savedVertexStack(t, issuer)
	stack.Spec.Providers["claude"], stack.Keys["claude"] = vertex.Spec.Providers["claude"], vertex.Keys["claude"]
	model := stack.Spec.Models["balanced"]
	model.Primary.Model = fixtureFoundationARN
	model.Fallback = []v1alpha1.Target{{Provider: "claude", Publisher: new("anthropic"), Model: vertexID}}
	stack.Spec.Models["balanced"] = model
	for _, name := range []string{"aws", "claude"} {
		p := stack.Spec.Providers[name]
		p.ServeAllModels = new(true)
		stack.Spec.Providers[name] = p
	}

	var mu sync.Mutex
	calls := map[string]int{}
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		calls[req.URL.Host]++
		switch req.URL.Host {
		case "bedrock.us-east-2.amazonaws.com":
			assert.Equal(t, http.MethodGet, req.Method)
			assert.True(t, strings.Contains(req.Header.Get("Authorization"), "Credential="+access+"/"))
			assert.True(t, req.Header.Get("X-Amz-Security-Token") == session)
			if req.URL.Path == bedrockFoundationPath {
				assert.Equal(t, "byOutputModality=TEXT", req.URL.RawQuery)
				return bedrockReply(200, fixtureFoundation), nil
			}
			assert.Equal(t, bedrockProfilesPath, req.URL.Path)
			assert.Equal(t, "maxResults=100", req.URL.RawQuery)
			return bedrockReply(403, "denied"), nil
		case "oauth2.googleapis.com":
			assert.Equal(t, issuer, vertexTestOAuthIssuer(t, req))
			assert.Empty(t, req.Header.Get("X-Amz-Security-Token"))
			return listingResponse(200, `{"access_token":"`+bearer+`","token_type":"Bearer"}`), nil
		case "aiplatform.googleapis.com":
			vertexTestListRequest(t, req, bearer, "")
			assert.Empty(t, req.Header.Get("X-Amz-Security-Token"))
			return listingResponse(200, `{"publisherModels":[`+testVertexSonnetRow+`]}`), nil
		default:
			return nil, fmt.Errorf("unexpected listing destination")
		}
	})

	checker := NewCatalogHealthChecker(transport, outbound.CustomEndpoints{})
	health, err := checker.Check(t.Context(), "mixed", stack)
	require.NoError(t, err)
	assert.Equal(t, map[string]HealthStatus{"aws": HealthPartial, "claude": HealthOK}, health.Providers)
	assert.Equal(t, ModelHealth{Primary: HealthOK, Fallback: []HealthStatus{HealthNotChecked}}, health.Models["balanced"])
	assert.Equal(t, map[string]int{"bedrock.us-east-2.amazonaws.com": 2, "oauth2.googleapis.com": 1, "aiplatform.googleapis.com": 1}, calls)
	aws, err := checker.AvailableModels(t.Context(), "mixed", stack, "aws")
	require.NoError(t, err)
	assert.Equal(t, CatalogProviderModels{Status: ListingPartial, ModelIDs: []string{fixtureFoundationID, fixtureFoundationARN}}, aws)
	google, err := checker.AvailableModels(t.Context(), "mixed", stack, "claude")
	require.NoError(t, err)
	assert.Equal(t, CatalogProviderModels{Status: ListingOK, ModelIDs: []string{vertexID}}, google)
	assert.Equal(t, map[string]int{"bedrock.us-east-2.amazonaws.com": 4, "oauth2.googleapis.com": 2, "aiplatform.googleapis.com": 2}, calls)

	lister := NewStackCatalogLister(transport, outbound.CustomEndpoints{})
	models, err := lister.ListModels(WithStackCatalog(callerContext(t, gatewayauth.CatalogAccounts), stack))
	require.NoError(t, err)
	rows := make(map[string][]catalog.ConfiguredCandidate)
	for _, row := range models {
		rows[row.ID] = row.Candidates
	}
	assert.Equal(t, []catalog.ConfiguredCandidate{{Provider: "bedrock", ProviderInstance: "aws", ModelID: fixtureFoundationARN}}, rows["aws/"+fixtureFoundationARN])
	assert.Equal(t, []catalog.ConfiguredCandidate{{Provider: "vertex", ProviderInstance: "claude", ModelID: vertexID, Publisher: catalog.VertexPublisherAnthropic}}, rows["claude/anthropic/"+vertexID])
	assert.Equal(t, map[string]int{"bedrock.us-east-2.amazonaws.com": 6, "oauth2.googleapis.com": 3, "aiplatform.googleapis.com": 3}, calls)
}

func TestBedrockInventory_TwoSourceOutcomes(t *testing.T) {
	page := func(code int, body string) func() *http.Response {
		return func() *http.Response { return bedrockReply(code, body) }
	}
	continuation := strings.TrimSuffix(fixtureProfile, "}") + `,"nextToken":"again"}`
	badCursor := strings.TrimSuffix(fixtureProfile, "}") + `,"nextToken":"https://arbitrary.invalid/"}`
	tests := []struct {
		name        string
		pages       []func() *http.Response
		status      ListingStatus
		idCount     int
		primary     HealthStatus
		knownModel  HealthStatus
		absentModel HealthStatus
	}{
		{"complete", []func() *http.Response{page(200, fixtureFoundation), page(200, fixtureProfile)}, ListingOK, 4, HealthOK, HealthOK, HealthUnknownModel},
		{"empty", []func() *http.Response{page(200, fixtureEmptyModel), page(200, fixtureEmptyProfile)}, ListingOK, 0, HealthUnknownModel, HealthUnknownModel, HealthUnknownModel},
		{"null first cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, strings.TrimSuffix(fixtureProfile, "}")+`,"nextToken":null}`)}, ListingOK, 4, HealthOK, HealthOK, HealthUnknownModel},
		{"null final cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, continuation), page(200, strings.TrimSuffix(fixtureProfile, "}")+`,"nextToken":null}`)}, ListingOK, 4, HealthOK, HealthOK, HealthUnknownModel},
		{"numeric cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, strings.TrimSuffix(fixtureProfile, "}")+`,"nextToken":1}`)}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"blank cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, strings.TrimSuffix(fixtureProfile, "}")+`,"nextToken":""}`)}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"long cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, strings.TrimSuffix(fixtureProfile, "}")+`,"nextToken":"`+strings.Repeat("x", listingCursorBytes+1)+`"}`)}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"foundation denied", []func() *http.Response{page(403, "private-error"), page(200, fixtureProfile)}, ListingPartial, 2, HealthOK, HealthNotChecked, HealthNotChecked},
		{"profiles denied", []func() *http.Response{page(200, fixtureFoundation), page(403, "private-error")}, ListingPartial, 2, HealthNotChecked, HealthOK, HealthNotChecked},
		{"empty accepted then denied", []func() *http.Response{page(200, fixtureEmptyModel), page(403, "private-error")}, ListingPartial, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
		{"denied and throttled", []func() *http.Response{page(403, "private-error"), page(429, "private-error")}, ListingRefused, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
		{"rejected and denied", []func() *http.Response{page(401, "private-error"), page(403, "private-error")}, ListingInvalidKey, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
		{"large and upstream down", []func() *http.Response{page(200, strings.Repeat("x", listingResponseBytes+1)), page(503, "private-error")}, ListingUnreachable, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
		{"large both", []func() *http.Response{page(200, strings.Repeat("x", listingResponseBytes+1)), page(200, strings.Repeat("x", listingResponseBytes+1))}, ListingNotChecked, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
		{"malformed body", []func() *http.Response{page(200, `{"modelSummaries":null}`), page(200, fixtureProfile)}, ListingPartial, 2, HealthOK, HealthNotChecked, HealthNotChecked},
		{"missing ID", []func() *http.Response{page(200, `{"modelSummaries":[{"modelArn":"`+fixtureFoundationARN+`"}]}`), page(200, fixtureProfile)}, ListingPartial, 3, HealthOK, HealthNotChecked, HealthNotChecked},
		{"unsupported ARN", []func() *http.Response{page(200, fixtureFoundation), page(200, `{"inferenceProfileSummaries":[{"inferenceProfileId":"name","inferenceProfileArn":"`+fixtureFoundationARN+`"}]}`)}, ListingPartial, 3, HealthNotChecked, HealthOK, HealthNotChecked},
		{"later page denied", []func() *http.Response{page(200, fixtureFoundation), page(200, continuation), page(403, "private-error")}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"page cap with repeated cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, continuation), page(200, continuation)}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"duplicates on terminal page", []func() *http.Response{page(200, fixtureFoundation), page(200, continuation), page(200, fixtureProfile)}, ListingOK, 4, HealthOK, HealthOK, HealthUnknownModel},
		{"url cursor", []func() *http.Response{page(200, fixtureFoundation), page(200, badCursor)}, ListingPartial, 4, HealthOK, HealthOK, HealthNotChecked},
		{"redirect", []func() *http.Response{func() *http.Response {
			r := bedrockReply(302, "private-error")
			r.Header = http.Header{"Location": {"https://arbitrary.invalid/"}}
			return r
		}, page(200, fixtureEmptyProfile)}, ListingPartial, 0, HealthNotChecked, HealthNotChecked, HealthNotChecked},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedBedrockCatalog("us-east-2", "fixture-credential", "fixture-session")
			targets := stack.Spec.Models["balanced"]
			targets.Fallback = []v1alpha1.Target{{Provider: "aws", Model: fixtureFoundationID}, {Provider: "aws", Model: "not-observed"}}
			stack.Spec.Models["balanced"] = targets
			var calls int
			checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "bedrock.us-east-2.amazonaws.com", r.URL.Host)
				i := calls
				calls++
				if i >= len(tc.pages) {
					t.Error("unexpected AWS request")
					return bedrockReply(500, ""), nil
				}
				return tc.pages[i](), nil
			}), outbound.CustomEndpoints{})
			result, err := checker.AvailableModels(t.Context(), "one", stack, "aws")
			require.NoError(t, err)
			assert.Equal(t, tc.status, result.Status)
			assert.Len(t, result.ModelIDs, tc.idCount)
			assert.Equal(t, len(tc.pages), calls)
			calls = 0
			health, err := checker.Check(t.Context(), "one", stack)
			require.NoError(t, err)
			assert.Equal(t, HealthStatus(tc.status), health.Providers["aws"])
			assert.Equal(t, ModelHealth{Primary: tc.primary, Fallback: []HealthStatus{tc.knownModel, tc.absentModel}}, health.Models["balanced"])
			assert.Equal(t, len(tc.pages), calls)
			for _, response := range []any{result, health} {
				body, err := json.Marshal(response)
				require.NoError(t, err)
				assert.NotContains(t, string(body), "private-error")
				assert.NotContains(t, string(body), "destination-ignored")
				assert.NotContains(t, string(body), "arbitrary.invalid")
			}
		})
	}
}

func TestBedrockInventory_DistinctIDAndTargetlessBudgets(t *testing.T) {
	rows := make([]json.RawMessage, maxListedModelIDs/2)
	for i := range rows {
		id := fmt.Sprintf("test.vendor-%04d-v1:0", i)
		rows[i] = json.RawMessage(fmt.Sprintf(`{"modelId":%q,"modelArn":%q}`, id, "arn:aws:bedrock:us-east-2::foundation-model/"+id))
	}
	body, err := json.Marshal(bedrockListingPage{Models: rows})
	require.NoError(t, err)
	stack := savedBedrockCatalog("us-east-2", "fixture-key-only", "")
	for _, tc := range []struct {
		name, profile string
		targetless    bool
		want          ListingStatus
	}{
		{"exact terminal cap", fixtureEmptyProfile, false, ListingOK},
		{"cap with valid continuation", `{"inferenceProfileSummaries":[],"nextToken":"more"}`, false, ListingPartial},
		{"cap with additional safe spellings", fixtureProfile, false, ListingPartial},
		{"targetless with valid continuation", `{"inferenceProfileSummaries":[],"nextToken":"more"}`, true, ListingPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path == bedrockFoundationPath {
					if tc.targetless {
						return bedrockReply(200, fixtureEmptyModel), nil
					}
					return bedrockReply(200, string(body)), nil
				}
				assert.Empty(t, r.URL.Query().Get("nextToken"))
				return bedrockReply(200, tc.profile), nil
			}), outbound.CustomEndpoints{})
			if tc.targetless {
				stack.Spec.Models = map[string]v1alpha1.Model{}
				health, err := checker.Check(t.Context(), "one", stack)
				require.NoError(t, err)
				assert.Empty(t, health.Models)
				assert.Equal(t, HealthStatus(tc.want), health.Providers["aws"])
			} else {
				result, err := checker.AvailableModels(t.Context(), "one", stack, "aws")
				require.NoError(t, err)
				assert.Equal(t, tc.want, result.Status)
				assert.Len(t, result.ModelIDs, maxListedModelIDs)
			}
			assert.Equal(t, 2, calls)
		})
	}
}

func TestBedrockHealth_MixedAtProviderCap(t *testing.T) {
	stack := savedBedrockCatalog("us-east-2", "fixture-at-cap", "")
	var mu sync.Mutex
	calls := make(map[string]int)
	for i := range healthMaxProviders {
		name := fmt.Sprintf("other-%d", i)
		stack.Spec.Providers[name] = v1alpha1.Provider{Type: "openai"}
		stack.Keys[name] = resource.RawSecureValue("fake-" + name)
	}
	checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Host == "api.openai.com" {
			calls[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer fake-")]++
			return bedrockReply(200, `{"data":[]}`), nil
		}
		calls["aws"]++
		if r.URL.Path == bedrockFoundationPath {
			return bedrockReply(200, fixtureEmptyModel), nil
		}
		return bedrockReply(200, fixtureEmptyProfile), nil
	}), outbound.CustomEndpoints{})
	result, err := checker.Check(t.Context(), "one", stack)
	require.NoError(t, err)
	assert.Equal(t, HealthOK, result.Providers["aws"])
	assert.Equal(t, HealthNotChecked, result.Providers["other-7"])
	assert.Equal(t, 2, calls["aws"])
	assert.Len(t, calls, healthMaxProviders)
	assert.NotContains(t, calls, "other-7")
}

func TestBedrockPicker_TraversalDeadline(t *testing.T) {
	const continuation = `{"inferenceProfileSummaries":[],"nextToken":"more"}`
	for _, tc := range []struct {
		name           string
		pageDelays     [3]time.Duration
		callerBudget   time.Duration
		wantElapsed    time.Duration
		wantStatus     ListingStatus
		wantProfiles   bool
		wantCalls      int
		profileStatus  int
		terminalCursor string
		stallFinalBody bool
	}{
		{name: "finishes after former deadline", pageDelays: [3]time.Duration{2 * time.Second, 2 * time.Second, time.Second}, wantElapsed: 5 * time.Second, wantStatus: ListingOK, wantProfiles: true, wantCalls: 3},
		{name: "one 30-second deadline across all pages and response bodies", pageDelays: [3]time.Duration{9 * time.Second, 9 * time.Second, time.Second}, wantElapsed: 30 * time.Second, wantStatus: ListingPartial, wantCalls: 3, stallFinalBody: true},
		{name: "earlier caller deadline", pageDelays: [3]time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}, callerBudget: 5 * time.Second, wantElapsed: 5 * time.Second, wantStatus: ListingPartial, wantCalls: 3},
		{name: "upstream refusal before deadline", pageDelays: [3]time.Duration{time.Second, time.Second}, wantElapsed: 2 * time.Second, wantStatus: ListingPartial, wantCalls: 2, profileStatus: 403},
		{name: "page cap before deadline", pageDelays: [3]time.Duration{time.Second, time.Second, time.Second}, wantElapsed: 3 * time.Second, wantStatus: ListingPartial, wantCalls: 3, terminalCursor: "also-more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.callerBudget > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.callerBudget)
					defer cancel()
				}
				start := time.Now()
				var calls int
				checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
					page := calls
					calls++
					if !assert.Less(t, page, len(tc.pageDelays)) {
						return nil, fmt.Errorf("unexpected listing page")
					}
					timer := time.NewTimer(tc.pageDelays[page])
					defer timer.Stop()
					select {
					case <-req.Context().Done():
						return nil, req.Context().Err()
					case <-timer.C:
					}
					switch {
					case page == 0:
						return bedrockReply(200, fixtureFoundation), nil
					case tc.profileStatus != 0:
						return bedrockReply(tc.profileStatus, ""), nil
					case page == 1:
						return bedrockReply(200, continuation), nil
					case tc.terminalCursor != "":
						return bedrockReply(200, fmt.Sprintf(`{"inferenceProfileSummaries":[],"nextToken":%q}`, tc.terminalCursor)), nil
					case tc.stallFinalBody:
						return &http.Response{StatusCode: 200, Body: &cancelledBedrockBody{ctx: req.Context(), closed: make(chan struct{})}}, nil
					default:
						return bedrockReply(200, fixtureProfile), nil
					}
				}), outbound.CustomEndpoints{})
				stack := savedBedrockCatalog("us-east-2", "fixture-deadline", "")
				result, err := checker.AvailableModels(ctx, "one", stack, "aws")
				require.NoError(t, err)
				assert.Equal(t, tc.wantElapsed, time.Since(start))
				assert.Equal(t, tc.wantCalls, calls)
				assert.Equal(t, tc.wantStatus, result.Status)
				if tc.wantProfiles {
					assert.Len(t, result.ModelIDs, 4)
					assert.Contains(t, result.ModelIDs, savedProfile)
				} else {
					assert.Equal(t, []string{fixtureFoundationID, fixtureFoundationARN}, result.ModelIDs)
				}
			})
		})
	}
}

func TestBedrockPicker_OtherListingDeadlinesUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		want time.Duration
	}{
		{name: "Bedrock health", want: 3 * time.Second},
		{name: "Bedrock discovery", want: 2 * time.Second},
		{name: "OpenAI picker", want: 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := callerContext(t, gatewayauth.CatalogAccounts)
				stack := savedBedrockCatalog("us-east-2", "fixture-deadline", "")
				calls := 0
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
				checker := NewCatalogHealthChecker(transport, outbound.CustomEndpoints{})
				start := time.Now()
				switch tc.name {
				case "Bedrock health":
					_, err := checker.Check(ctx, "one", stack)
					require.NoError(t, err)
				case "Bedrock discovery":
					p := stack.Spec.Providers["aws"]
					p.ServeAllModels = new(true)
					stack.Spec.Providers["aws"] = p
					models, err := NewStackCatalogLister(transport, outbound.CustomEndpoints{}).ListModels(WithStackCatalog(ctx, stack))
					require.NoError(t, err)
					require.Len(t, models, 1)
					assert.Equal(t, []string{"assistant"}, models[0].Aliases)
				case "OpenAI picker":
					stack.Spec.Providers["gpt"] = v1alpha1.Provider{Type: "openai"}
					stack.Keys["gpt"] = "fixture-gpt-key"
					_, err := checker.AvailableModels(ctx, "one", stack, "gpt")
					require.NoError(t, err)
				}
				assert.Equal(t, tc.want, time.Since(start))
				assert.Equal(t, 1, calls)
			})
		})
	}
}

func TestBedrockListing_CancelBodyReleasesActionSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stack := savedBedrockCatalog("us-east-2", "fixture-cancel", "")
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		started, closed, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Context().Value(bedrockCancelTestKey{}) != nil {
				close(started)
				return &http.Response{StatusCode: 200, Body: &cancelledBedrockBody{ctx: r.Context(), closed: closed}}, nil
			}
			if r.URL.Path == bedrockFoundationPath {
				return bedrockReply(200, fixtureEmptyModel), nil
			}
			return bedrockReply(200, fixtureEmptyProfile), nil
		}), outbound.CustomEndpoints{})
		go func() {
			defer close(done)
			_, _ = checker.AvailableModels(context.WithValue(ctx, bedrockCancelTestKey{}, true), "one", stack, "aws")
		}()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("listing did not reach the mock body")
		}
		time.Sleep(4 * time.Second)
		_, err := checker.Check(t.Context(), "one", stack)
		require.ErrorIs(t, err, ErrCatalogHealthBusy)
		cancelAt := time.Now()
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("AWS body did not stop after cancellation")
		}
		select {
		case <-closed:
		default:
			t.Fatal("AWS body was not closed")
		}
		assert.Zero(t, time.Since(cancelAt))
		result, err := checker.AvailableModels(t.Context(), "one", stack, "aws")
		require.NoError(t, err)
		assert.Equal(t, ListingOK, result.Status)
	})
}

func TestOperatorDiscovery_NeverProbesBedrock(t *testing.T) {
	file := config.File{Providers: map[string]config.Provider{
		"a-aws": {Type: "bedrock", Region: "us-east-2", ServeAllModels: true},
	}}
	for i := range healthMaxProviders {
		name := fmt.Sprintf("gpt-%d", i)
		file.Providers[name] = config.Provider{Type: "openai", ServeAllModels: true}
	}
	listings := newCatalogDiscoveryListings(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "api.openai.com", req.URL.Host)
		return listingResponse(200, `{"data":[{"id":"gpt-test"}]}`), nil
	}))
	infos := listings.appendUnlistedModels(t.Context(), discoveryInventoryKey{revision: "startup"}, file, nil,
		func(name string) config.ResolvedProvider {
			return config.ResolvedProvider{Type: file.Providers[name].Type, APIKey: "fake-gpt"}
		}, nil, nil)
	require.Len(t, infos, healthMaxProviders)
	_, err := unlistedGroup(file, "a-aws/"+fixtureFoundationID)
	require.ErrorIs(t, err, catalog.ErrUnknownModel)
}

func TestBedrockDiscovery_IsolatesAccountsAndCachesOnlyComplete(t *testing.T) {
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	stack := savedBedrockCatalog("us-east-2", "key-a-only", "")
	stack.ResourceVersion = "same-revision"
	p := stack.Spec.Providers["aws"]
	p.ServeAllModels = new(true)
	p.ModelBlocklist = []string{fixtureFoundationID}
	stack.Spec.Providers["aws"] = p
	calls := 0
	partial := true
	lister := NewStackCatalogLister(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == bedrockFoundationPath {
			return bedrockReply(200, fixtureFoundation), nil
		}
		if partial {
			return bedrockReply(403, "echo-private"), nil
		}
		id := "discovered-a"
		for _, tc := range [][2]string{{"key-b-only", "discovered-b"}, {"key-a-rotated", "discovered-rotated"}} {
			if strings.Contains(r.Header.Get("Authorization"), "Credential="+tc[0]+"/") {
				id = tc[1]
			}
		}
		return bedrockReply(200, `{"inferenceProfileSummaries":[{"inferenceProfileId":"`+id+`","inferenceProfileArn":"arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/`+id+`"}]}`), nil
	}), outbound.CustomEndpoints{})
	discover := func(wantSuffix string, wantCalls int) {
		t.Helper()
		infos, err := lister.ListModels(WithStackCatalog(ctx, stack))
		require.NoError(t, err)
		require.NotEmpty(t, infos)
		assert.Equal(t, []string{"assistant"}, infos[0].Aliases)
		if wantSuffix == "" {
			assert.Len(t, infos, 1, "blocked ID and ARN must both be absent")
		} else {
			require.Len(t, infos, 3)
			assert.Equal(t, "aws/"+wantSuffix, infos[2].ID)
		}
		assert.Equal(t, wantCalls, calls)
	}
	discover("", 2)
	discover("", 4)
	partial = false
	discover("discovered-a", 6)
	discover("discovered-a", 6)

	other := savedBedrockCatalog("us-east-2", "key-b-only", "")
	checked, keys, err := parseStackCatalog(other, outbound.CustomEndpoints{})
	require.NoError(t, err)
	getIDs := func(id healthCatalogID, instance string) []string {
		key := discoveryInventoryKey{catalog: id, revision: stack.ResourceVersion, provider: instance}
		return lister.listings.inventoryIDs(ctx, key, func(ctx context.Context) (CatalogProviderModels, bool) {
			return lister.listings.checker.inventoryFor(ctx, other, checked, "aws", nil, listingKeyMatcher(keys))
		})
	}
	assert.Contains(t, getIDs(healthCatalogID{"another-namespace", stack.Name}, "aws"), "discovered-b")
	assert.Equal(t, 8, calls)
	verified, ok := gatewayauth.CallerFromContext(ctx)
	require.True(t, ok)
	assert.Contains(t, getIDs(healthCatalogID{verified.Namespace, "another-catalog"}, "aws"), "discovered-b")
	assert.Contains(t, getIDs(healthCatalogID{verified.Namespace, stack.Name}, "another-provider"), "discovered-b")
	assert.Equal(t, 12, calls)
	discover("discovered-a", 12)

	stack.Keys = savedBedrockCatalog("us-east-2", "key-a-rotated", "").Keys
	stack.ResourceVersion = "rotated-revision"
	discover("discovered-rotated", 14)
	discover("discovered-rotated", 14)
	stack.ResourceVersion = ""
	discover("discovered-rotated", 16)
	discover("discovered-rotated", 18)
}

func TestBedrockInventory_RejectsCredentialAndSigningEchoes(t *testing.T) {
	stack := savedBedrockCatalog("us-east-2", "credential-echo", "session-echo+/=")
	stack.Spec.Providers["other"] = v1alpha1.Provider{Type: "openai"}
	stack.Keys["other"] = "another-saved-secret"
	var calls int
	checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == bedrockFoundationPath {
			return bedrockReply(200, `{"modelSummaries":[{"modelId":"model-credential-echo","modelArn":"`+fixtureFoundationARN+`"},{"modelId":"another-saved-secret","modelArn":"`+fixtureFoundationARN+`"}]}`), nil
		}
		_, signature, _ := strings.Cut(r.Header.Get("Authorization"), "Signature=")
		return bedrockReply(200, `{"inferenceProfileSummaries":[{"inferenceProfileId":"`+signature+`","inferenceProfileArn":"`+savedProfile+`"}],"nextToken":"session-echo%2B%2F%3D"}`), nil
	}), outbound.CustomEndpoints{})
	result, err := checker.AvailableModels(t.Context(), "one", stack, "aws")
	require.NoError(t, err)
	assert.Equal(t, CatalogProviderModels{Status: ListingPartial, ModelIDs: []string{savedProfile, fixtureFoundationARN}}, result)
	assert.Equal(t, 2, calls, "unsafe cursor must not be sent to AWS")
}

type bedrockCancelTestKey struct{}

type cancelledBedrockBody struct {
	ctx    context.Context
	closed chan struct{}
}

func (b *cancelledBedrockBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *cancelledBedrockBody) Close() error {
	close(b.closed)
	return nil
}
