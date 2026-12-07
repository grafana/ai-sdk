package service

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
)

const testVertexSonnetRow = `{"name":"publishers/anthropic/models/claude-sonnet-4-6","versionId":"1234"}`
const testVertexOpusRow = `{"name":"publishers/anthropic/models/claude-opus-4-7","versionId":"5"}`

func vertexTestOAuthIssuer(t *testing.T, req *http.Request) string {
	t.Helper()
	assert.Equal(t, config.VertexTokenEndpoint, req.URL.String())
	assert.Equal(t, http.MethodPost, req.Method)
	if !assert.NoError(t, req.ParseForm()) {
		return ""
	}
	assert.Equal(t, "urn:ietf:params:oauth:grant-type:jwt-bearer", req.PostForm.Get("grant_type"))
	parts := strings.Split(req.PostForm.Get("assertion"), ".")
	if !assert.Len(t, parts, 3, "expected signed JWT assertion") {
		return ""
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if !assert.NoError(t, err) {
		return ""
	}
	var claims struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Scope    string `json:"scope"`
	}
	if !assert.NoError(t, json.Unmarshal(body, &claims)) {
		return ""
	}
	assert.Equal(t, config.VertexTokenEndpoint, claims.Audience)
	assert.Equal(t, vertexCloudScope, claims.Scope)
	return claims.Issuer
}

func vertexTestListRequest(t *testing.T, req *http.Request, bearer, cursor string) {
	t.Helper()
	assert.Equal(t, vertexPublisherEndpoint, req.URL.Scheme+"://"+req.URL.Host+req.URL.Path)
	assert.Equal(t, http.MethodGet, req.Method)
	assert.Nil(t, req.Body)
	assert.Equal(t, "Bearer "+bearer, req.Header.Get("Authorization"))
	assert.Empty(t, req.Header.Get("X-Goog-User-Project"))
	assert.Equal(t, vertexListingPageSize, req.URL.Query().Get("pageSize"))
	assert.Equal(t, cursor, req.URL.Query().Get("pageToken"))
	_, ok := req.Context().Deadline()
	assert.True(t, ok)
}

func TestCatalogVertexPublisherHealth(t *testing.T) {
	const issuer, bearer = "probe-identity@example.invalid", "vertex-probe-bearer"
	stack := savedVertexStack(t, issuer)
	for _, tc := range []struct {
		name      string
		oauth     int
		listing   int
		body      string
		want      HealthStatus
		transport bool
	}{
		{name: "membership and pending page are not target evidence", listing: 200, body: `{"publisherModels":[` + testVertexSonnetRow + `],"nextPageToken":"do-not-follow"}`, want: HealthOK},
		{name: "valid empty page", listing: 200, body: `{"publisherModels":[]}`, want: HealthOK},
		{name: "omitted repeated field", listing: 200, body: `{}`, want: HealthOK},
		{name: "null repeated field", listing: 200, body: `{"publisherModels":null}`, want: HealthOK},
		{name: "cursor only page no follow", listing: 200, body: `{"nextPageToken":"do-not-follow"}`, want: HealthOK},
		{name: "null response not a page", listing: 200, body: `null`, want: HealthRefused},
		{name: "array response not a page", listing: 200, body: `[]`, want: HealthRefused},
		{name: "null repeated element", listing: 200, body: `{"publisherModels":[null]}`, want: HealthRefused},
		{name: "listing permission", listing: 403, body: issuer + bearer, want: HealthRefused},
		{name: "rejected token", listing: 401, want: HealthInvalidKey},
		{name: "throttled listing", listing: 429, want: HealthRefused},
		{name: "listing server failure", listing: 503, want: HealthUnreachable},
		{name: "listing redirect", listing: 307, want: HealthRefused},
		{name: "malformed listing", listing: 200, body: `{"publisherModels":"wrong-shape"}`, want: HealthRefused},
		{name: "oversize listing", listing: 200, body: strings.Repeat(" ", listingResponseBytes+1), want: HealthNotChecked},
		{name: "invalid grant", oauth: 400, body: `{"error":"invalid_grant","error_description":"` + issuer + `"}`, want: HealthInvalidKey},
		{name: "invalid client", oauth: 400, body: `{"error":"invalid_client","error_description":{"vendor":"opaque"}}`, want: HealthInvalidKey},
		{name: "nonstandard error member", oauth: 400, body: `{"Error":"invalid_grant"}`, want: HealthRefused},
		{name: "code is case sensitive", oauth: 400, body: `{"error":"INVALID_GRANT"}`, want: HealthRefused},
		{name: "description is not a code", oauth: 400, body: `{"error":"invalid_request","error_description":"invalid_grant"}`, want: HealthRefused},
		{name: "opaque response", oauth: 400, body: bearer, want: HealthRefused},
		{name: "OAuth server failure", oauth: 503, body: `{"error":"invalid_grant"}`, want: HealthUnreachable},
		{name: "OAuth redirect", oauth: 307, want: HealthRefused},
		{name: "OAuth transport failure", transport: true, want: HealthUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var exchanges, listings atomic.Int32
			checker := NewCatalogHealthChecker(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "oauth2.googleapis.com":
					exchanges.Add(1)
					assert.Equal(t, issuer, vertexTestOAuthIssuer(t, r))
					if tc.transport {
						return nil, errors.New(issuer + bearer)
					}
					if tc.oauth != 0 {
						resp := listingResponse(tc.oauth, tc.body)
						resp.Header = http.Header{"Location": {"https://do-not-follow.invalid/"}}
						return resp, nil
					}
					return listingResponse(200, `{"access_token":"`+bearer+`","token_type":"Bearer","expires_in":3600}`), nil
				case "aiplatform.googleapis.com":
					listings.Add(1)
					vertexTestListRequest(t, r, bearer, "")
					return listingResponse(tc.listing, tc.body), nil
				case "api.anthropic.com":
					return listingResponse(200, `{"data":[{"id":"gpt-small"}],"has_more":false}`), nil
				default:
					t.Error("unexpected probe destination")
					return nil, errors.New("unexpected probe destination")
				}
			}), outbound.CustomEndpoints{})
			got, err := checker.Check(t.Context(), "stack", stack)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Providers["claude"])
			assert.Equal(t, HealthOK, got.Providers["gpt"])
			assert.Equal(t, HealthNotChecked, got.Models["balanced"].Primary)
			assert.EqualValues(t, 1, exchanges.Load())
			if tc.oauth != 0 || tc.transport {
				assert.Zero(t, listings.Load())
			} else {
				assert.EqualValues(t, 1, listings.Load())
			}
			payload, err := json.Marshal(got)
			require.NoError(t, err)
			assert.NotContains(t, string(payload), issuer)
			assert.NotContains(t, string(payload), bearer)
		})
	}
}

func TestCatalogVertexWriterInventory(t *testing.T) {
	const issuer, bearer = "picker-account@example.invalid", "picker-secret-bearer"
	for _, tc := range []struct {
		name, first, next       string
		firstStatus, nextStatus int
		want                    ListingStatus
		ids                     []string
	}{
		{name: "live pages include independently mapped model", first: `{"nextPageToken":"next+/%="}`,
			next: `{"publisherModels":[{"name":"publishers/anthropic/models/claude-opus-4-6","versionId":"4"},` + testVertexSonnetRow + `]}`,
			want: ListingOK, ids: []string{"claude-opus-4-6", "claude-sonnet-4-6"}},
		{name: "valid unknown IDs and IDs outside known regions are not filtered",
			first: `{"publisherModels":[` + testVertexOpusRow + `,{"name":"publishers/anthropic/models/claude-test-future","versionId":"20251001"},` + testVertexSonnetRow + `]}`,
			want:  ListingOK, ids: []string{"claude-opus-4-7", "claude-sonnet-4-6", "claude-test-future"}},
		{name: "partial after later refusal", first: `{"publisherModels":[` + testVertexSonnetRow + `],"nextPageToken":"next+/%="}`,
			next: bearer, nextStatus: http.StatusForbidden, want: ListingPartial, ids: []string{"claude-sonnet-4-6"}},
		{name: "valid empty listing", first: `{}`, want: ListingOK, ids: []string{}},
		{name: "bare publisher slug is returned without its versionId",
			first: `{"publisherModels":[{"name":"publishers/anthropic/models/claude-opus-5-5","versionId":"20251001"}]}`,
			want:  ListingOK, ids: []string{"claude-opus-5-5"}},
		{name: "invalid rows do not hide valid rows",
			first: `{"publisherModels":[null,{"name":34},"not-an-object",{"name":"publishers/google/models/claude-unexpected"},{"name":"publishers/anthropic/models/nested/path"},` + testVertexSonnetRow + `]}`,
			want:  ListingPartial, ids: []string{"claude-sonnet-4-6"}},
		{name: "credential echoes are not selectable",
			first: `{"publisherModels":[{"name":"publishers/anthropic/models/` + bearer + `"},{"name":"publishers/anthropic/models/eyJx.eyJy.fake-assertion"}]}`,
			want:  ListingPartial, ids: []string{}},
		{name: "observed Haiku alias and pin deduplicate independently of versionId",
			first: `{"publisherModels":[{"name":"publishers/anthropic/models/claude-haiku-4-5","versionId":"1"},{"name":"publishers/anthropic/models/claude-haiku-4-5@20251001","versionId":"42"}]}`,
			want:  ListingOK, ids: []string{"claude-haiku-4-5@20251001"}},
		{name: "credential in cursor is not forwarded", first: `{"nextPageToken":"foreshadow-` + issuer + `"}`,
			want: ListingPartial, ids: []string{}},
		{name: "publisher denied", first: issuer + bearer, firstStatus: http.StatusForbidden, want: ListingRefused, ids: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, issuer)
			p := stack.Spec.Providers["claude"]
			p.Location, p.ServeAllModels = new("us-central1"), new(false)
			stack.Spec.Providers["claude"] = p
			var calls []string
			checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "oauth2.googleapis.com" {
					calls = append(calls, "token")
					assert.Equal(t, issuer, vertexTestOAuthIssuer(t, req))
					return listingResponse(200, `{"access_token":"`+bearer+`","token_type":"Bearer"}`), nil
				}
				if req.Method != http.MethodGet || req.URL.Path != "/v1beta1/publishers/anthropic/models" {
					t.Error("writer listing must not invoke a model")
					return nil, errors.New("unexpected outbound call")
				}
				cursor := req.URL.Query().Get("pageToken")
				calls = append(calls, cursor)
				if cursor == "" {
					vertexTestListRequest(t, req, bearer, "")
					return listingResponse(cmp.Or(tc.firstStatus, http.StatusOK), tc.first), nil
				}
				vertexTestListRequest(t, req, bearer, "next+/%=")
				return listingResponse(cmp.Or(tc.nextStatus, http.StatusOK), tc.next), nil
			}), outbound.CustomEndpoints{})
			wantCalls := []string{"token", ""}
			if tc.next != "" {
				wantCalls = append(wantCalls, "next+/%=")
			}
			for range 2 {
				got, err := checker.AvailableModels(t.Context(), "stack", stack, "claude")
				require.NoError(t, err)
				assert.Equal(t, CatalogProviderModels{Status: tc.want, ModelIDs: tc.ids}, got)
			}
			assert.Equal(t, append(slices.Clone(wantCalls), wantCalls...), calls, "writer listing is neither cached nor gated by discovery opt-in")
		})
	}
}

func TestCatalogVertexWriterInventory_BoundsReturnedIDs(t *testing.T) {
	rows := make([]map[string]string, 0, maxListedModelIDs+1)
	for n := range maxListedModelIDs + 1 {
		rows = append(rows, map[string]string{"name": fmt.Sprintf("%sclaude-test-%03d", vertexPublisherPrefix, n)})
	}
	payload, err := json.Marshal(map[string]any{"publisherModels": rows, "nextPageToken": "do-not-follow"})
	require.NoError(t, err)
	var calls int
	checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "oauth2.googleapis.com" {
			return listingResponse(200, `{"access_token":"cap-test-bearer","token_type":"Bearer"}`), nil
		}
		calls++
		vertexTestListRequest(t, req, "cap-test-bearer", "")
		return listingResponse(200, string(payload)), nil
	}), outbound.CustomEndpoints{})
	got, err := checker.AvailableModels(t.Context(), "stack", savedVertexStack(t, "cap-picker@example.invalid"), "claude")
	require.NoError(t, err)
	assert.Equal(t, ListingPartial, got.Status)
	assert.Len(t, got.ModelIDs, maxListedModelIDs)
	assert.Equal(t, 1, calls)
}

func TestCatalogVertexWriterInventory_CanceledReadStopsPaging(t *testing.T) {
	stack := savedVertexStack(t, "canceled-picker@example.invalid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls []string
	checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Host)
		if req.URL.Host == "oauth2.googleapis.com" {
			return listingResponse(200, `{"access_token":"cancel-picker-bearer","token_type":"Bearer"}`), nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: failingVertexRead(func() error {
			cancel()
			return req.Context().Err()
		})}, nil
	}), outbound.CustomEndpoints{})
	got, err := checker.AvailableModels(ctx, "stack", stack, "claude")
	require.NoError(t, err)
	assert.Equal(t, CatalogProviderModels{Status: ListingNotChecked, ModelIDs: []string{}}, got)
	assert.Equal(t, []string{"oauth2.googleapis.com", "aiplatform.googleapis.com"}, calls)
}

func TestCatalogVertexDiscoveryEvidenceAndCache(t *testing.T) {
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	first := savedVertexStack(t, "first@example.invalid")
	first.Name, first.ResourceVersion = "team", "10"
	second := savedVertexStack(t, "rotated@example.invalid")
	second.Name, second.ResourceVersion = "team", "11"
	var exchanges, listings atomic.Int32
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			exchanges.Add(1)
			issuer := vertexTestOAuthIssuer(t, r)
			bearer := "original"
			if issuer == "rotated@example.invalid" {
				bearer = "rotated"
			} else {
				assert.Equal(t, "first@example.invalid", issuer)
			}
			return listingResponse(200, `{"access_token":"`+bearer+`","token_type":"Bearer"}`), nil
		}
		listings.Add(1)
		if r.Header.Get("Authorization") == "Bearer rotated" {
			vertexTestListRequest(t, r, "rotated", "")
			return listingResponse(403, `{"error":"publisher refused"}`), nil
		}
		if r.URL.Query().Get("pageToken") == "" {
			vertexTestListRequest(t, r, "original", "")
			return listingResponse(200, `{"publisherModels":[`+testVertexSonnetRow+`,{"name":"publishers/anthropic/models/claude-unknown","versionId":"20251201"},{"name":"publishers/google/models/claude-opus-4-7"}],"nextPageToken":"opaque+/%="}`), nil
		}
		vertexTestListRequest(t, r, "original", "opaque+/%=")
		return listingResponse(200, `{"publisherModels":[`+testVertexOpusRow+`],"nextPageToken":"mapping-exhausted"}`), nil
	})
	lister := NewStackCatalogLister(transport, outbound.CustomEndpoints{})
	list := func(stack StackCatalog) []catalog.ModelInfo {
		t.Helper()
		models, err := lister.ListModels(WithStackCatalog(ctx, stack))
		require.NoError(t, err)
		return models
	}
	models := list(first)
	ids := func(models []catalog.ModelInfo) []string {
		ids := make([]string, 0, len(models))
		for _, model := range models {
			ids = append(ids, model.ID)
		}
		return ids
	}
	const sonnet = "claude/anthropic/claude-sonnet-4-6"
	assert.Contains(t, ids(models), sonnet)
	assert.Contains(t, ids(models), "claude/anthropic/claude-opus-4-7")
	assert.NotContains(t, ids(models), "claude/claude-sonnet-4-6")
	assert.NotContains(t, ids(models), "claude/anthropic/claude-sonnet-4-6@1234")
	assert.Len(t, models, len(first.Spec.Models)+2)
	body, err := (providerv4.DiscoveryProjection{}).ProjectDiscovery(models)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"modelId":"`+sonnet+`"`)
	for _, row := range models {
		if row.ID == sonnet {
			require.Len(t, row.Candidates, 1)
			assert.Equal(t, config.VertexPublisherAnthropic, row.Candidates[0].Publisher)
			assert.Equal(t, "claude-sonnet-4-6", row.Candidates[0].ModelID)
		}
	}
	assert.Contains(t, string(body), `"description":"`+vertexDiscoveryHint+`"`)
	for _, secret := range []string{"original", "first@example.invalid", "opaque+/%=", "publisherModels", "versionId"} {
		assert.NotContains(t, string(body), secret)
	}
	assert.Equal(t, ids(models), ids(list(first)))
	assert.EqualValues(t, 1, exchanges.Load())
	assert.EqualValues(t, 2, listings.Load())

	caller, verified := gatewayauth.CallerFromContext(ctx)
	require.True(t, verified)
	slot := healthCatalogID{namespace: caller.Namespace, name: first.Name}
	require.True(t, lister.listings.checker.admit(slot))
	assert.Equal(t, models, list(first), "warm Vertex rows survive admission refusal")
	assert.Len(t, list(second), len(second.Spec.Models), "another revision cannot reuse rows even while admission is busy")
	assert.EqualValues(t, 1, exchanges.Load())
	assert.EqualValues(t, 2, listings.Load())
	lister.listings.checker.release(slot)

	assert.Len(t, list(second), len(second.Spec.Models), "rotated failures preserve all configured rows without reusing old evidence")
	assert.EqualValues(t, 2, exchanges.Load())
	assert.EqualValues(t, 3, listings.Load())
	assert.Equal(t, ids(models), ids(list(first)))
	assert.EqualValues(t, 2, exchanges.Load())

	other := first
	other.Name = "other"
	assert.Equal(t, ids(models), ids(list(other)))
	assert.EqualValues(t, 3, exchanges.Load())
}

func TestCatalogVertexDiscoveryPartialAndEligibility(t *testing.T) {
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	for _, tc := range []struct {
		name, location, next string
		block, shadow        bool
		legacyShadow         bool
		malformedSibling     bool
		failNext, wantHint   bool
		listings, exchanges  int32
	}{
		{name: "unmapped location", location: "us-central1"},
		{name: "literal block", location: "us-east5", block: true},
		{name: "configured alias shadow", location: "us-east5", shadow: true},
		{name: "old-shaped alias does not shadow qualified ID", location: "us-east5", legacyShadow: true, wantHint: true, exchanges: 1, listings: 1},
		{name: "ineligible mapping does not keep paging", location: "global", block: true, next: "never-fetch", exchanges: 1, listings: 1},
		{name: "malformed sibling preserves valid hint", location: "us-east5", malformedSibling: true, wantHint: true, exchanges: 1, listings: 1},
		{name: "partial failed page not cached", location: "global", next: "continue", failNext: true, wantHint: true, exchanges: 2, listings: 4},
		{name: "echoed bearer cursor not followed", location: "global", next: "prefix-cursor-test-bearer", wantHint: true, exchanges: 1, listings: 1},
		{name: "repeated cursor", location: "global", next: "repeated", wantHint: true, exchanges: 1, listings: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, "local@example.invalid")
			stack.Name, stack.ResourceVersion = "team", "22"
			p := stack.Spec.Providers["claude"]
			p.Location = new(tc.location)
			if tc.block {
				p.ModelBlocklist = []string{"anthropic/claude-sonnet-4-6"}
			}
			stack.Spec.Providers["claude"] = p
			const selector = "claude/anthropic/claude-sonnet-4-6"
			if tc.shadow || tc.legacyShadow {
				shadowed := selector
				if tc.legacyShadow {
					shadowed = "claude/claude-sonnet-4-6"
				}
				backup := stack.Spec.Models["balanced"]
				backup.Aliases = append(backup.Aliases, shadowed)
				stack.Spec.Models["balanced"] = backup
			}
			var exchanges, listings atomic.Int32
			lister := NewStackCatalogLister(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					exchanges.Add(1)
					return listingResponse(200, `{"access_token":"cursor-test-bearer","token_type":"Bearer"}`), nil
				}
				listings.Add(1)
				if tc.failNext && req.URL.Query().Get("pageToken") != "" {
					return listingResponse(503, "not surfaced"), nil
				}
				row := testVertexSonnetRow
				if tc.malformedSibling {
					row = `{"versionId":"1"},` + row
				}
				if tc.block && tc.location == "global" {
					row = testVertexOpusRow
				}
				return listingResponse(200, fmt.Sprintf(`{"publisherModels":[%s],"nextPageToken":%q}`, row, tc.next)), nil
			}), outbound.CustomEndpoints{})
			for range 2 {
				rows, err := lister.ListModels(WithStackCatalog(ctx, stack))
				require.NoError(t, err)
				assert.Equal(t, tc.wantHint, slices.ContainsFunc(rows, func(row catalog.ModelInfo) bool { return row.ID == selector }))
				assert.Equal(t, "balanced", rows[0].ID)
			}
			assert.Equal(t, tc.exchanges, exchanges.Load())
			assert.Equal(t, tc.listings, listings.Load())
		})
	}
}

func TestCatalogVertexHealthCancelsDuringOAuth(t *testing.T) {
	stack := savedVertexStack(t, "canceled@example.invalid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var oauth, publisher atomic.Int32
	checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "oauth2.googleapis.com":
			oauth.Add(1)
			deadline, ok := req.Context().Deadline()
			assert.True(t, ok)
			assert.LessOrEqual(t, time.Until(deadline), listingProviderTimeout)
			cancel()
			return nil, req.Context().Err()
		case "aiplatform.googleapis.com":
			publisher.Add(1)
		}
		return listingResponse(200, `{"data":[],"has_more":false}`), nil
	}), outbound.CustomEndpoints{})
	health, err := checker.Check(ctx, "stack", stack)
	require.NoError(t, err)
	assert.Equal(t, HealthNotChecked, health.Providers["claude"])
	assert.EqualValues(t, 1, oauth.Load())
	assert.Zero(t, publisher.Load())
}

func TestCatalogVertexHealthDeadlineExpiresBeforePublisherGET(t *testing.T) {
	stack := savedVertexStack(t, "over-budget@example.invalid")
	delete(stack.Spec.Providers, "gpt")
	delete(stack.Keys, "gpt")
	delete(stack.Spec.Models, "fast")
	balanced := stack.Spec.Models["balanced"]
	balanced.Fallback = nil
	stack.Spec.Models["balanced"] = balanced
	synctest.Test(t, func(t *testing.T) {
		var exchanges atomic.Int32
		checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "oauth2.googleapis.com" {
				t.Error("publisher GET after provider deadline")
				return nil, errors.New("unexpected probe")
			}
			exchanges.Add(1)
			<-req.Context().Done()
			assert.ErrorIs(t, req.Context().Err(), context.DeadlineExceeded)
			return listingResponse(200, `{"access_token":"late-bearer","token_type":"Bearer"}`), nil
		}), outbound.CustomEndpoints{})
		health, err := checker.Check(t.Context(), "stack", stack)
		require.NoError(t, err)
		assert.Equal(t, HealthNotChecked, health.Providers["claude"])
		assert.EqualValues(t, 1, exchanges.Load())
	})
}

type failingVertexRead func() error

func (f failingVertexRead) Read([]byte) (int, error) { return 0, f() }
func (f failingVertexRead) Close() error             { return nil }

func TestCatalogVertexHealthInterruptedRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		health HealthStatus
		host   string
		cancel bool
	}{
		{name: "interrupted OAuth response", host: "oauth2.googleapis.com", cancel: true, health: HealthNotChecked},
		{name: "live OAuth body failure", host: "oauth2.googleapis.com", health: HealthUnreachable},
		{name: "interrupted publisher response", host: "aiplatform.googleapis.com", cancel: true, health: HealthNotChecked},
		{name: "live publisher body failure", host: "aiplatform.googleapis.com", health: HealthUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, "canceled@example.invalid")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var reads atomic.Int32
			checker := NewCatalogHealthChecker(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == tc.host {
					reads.Add(1)
					return &http.Response{StatusCode: 200, Body: failingVertexRead(func() error {
						if tc.cancel {
							cancel()
							return req.Context().Err()
						}
						return io.ErrUnexpectedEOF
					})}, nil
				}
				if req.URL.Host == "oauth2.googleapis.com" {
					return listingResponse(200, `{"access_token":"read-test-bearer","token_type":"Bearer"}`), nil
				}
				assert.NotEqual(t, "aiplatform.googleapis.com", req.URL.Host, "no listing after failed OAuth")
				return listingResponse(200, `{"data":[],"has_more":false}`), nil
			}), outbound.CustomEndpoints{})
			health, err := checker.Check(ctx, "stack", stack)
			require.NoError(t, err)
			assert.Equal(t, tc.health, health.Providers["claude"])
			assert.EqualValues(t, 1, reads.Load())
		})
	}
}

func TestCatalogVertexDiscovery_CursorOnlyAndSiblingCredentials(t *testing.T) {
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	const sibling = "sibling-marker@example.invalid"
	for _, tc := range []struct {
		name, cursor string
		listings     int32
	}{
		{name: "legitimate opaque cursor", cursor: "opaque+/%=", listings: 2},
		{name: "sibling credential inside cursor", cursor: "prefix-" + sibling, listings: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, "selected@example.invalid")
			unused := savedVertexStack(t, sibling)
			siblingProvider := unused.Spec.Providers["claude"]
			siblingProvider.ServeAllModels = new(false)
			stack.Spec.Providers["sibling"] = siblingProvider
			stack.Keys["sibling"] = unused.Keys["claude"]
			var exchanges, listings atomic.Int32
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					exchanges.Add(1)
					assert.Equal(t, "selected@example.invalid", vertexTestOAuthIssuer(t, req))
					return listingResponse(200, `{"access_token":"cursor-test-bearer","token_type":"Bearer"}`), nil
				}
				listings.Add(1)
				cursor := req.URL.Query().Get("pageToken")
				assert.NotContains(t, cursor, sibling)
				if cursor == "" {
					if tc.listings == 1 {
						return listingResponse(200, fmt.Sprintf(`{"publisherModels":[],"nextPageToken":%q}`, tc.cursor)), nil
					}
					return listingResponse(200, fmt.Sprintf(`{"nextPageToken":%q}`, tc.cursor)), nil
				}
				assert.Equal(t, tc.cursor, cursor)
				return listingResponse(200, `{"publisherModels":[`+testVertexSonnetRow+`]}`), nil
			})
			rows, err := NewStackCatalogLister(transport, outbound.CustomEndpoints{}).ListModels(WithStackCatalog(ctx, stack))
			require.NoError(t, err)
			assert.Equal(t, tc.listings == 2, slices.ContainsFunc(rows, func(row catalog.ModelInfo) bool {
				return row.ID == "claude/anthropic/claude-sonnet-4-6"
			}))
			assert.EqualValues(t, 1, exchanges.Load())
			assert.Equal(t, tc.listings, listings.Load())
		})
	}
}

func TestCatalogVertexDiscovery_IneligibleInstancesDoNotConsumeProbeSlots(t *testing.T) {
	stack := savedVertexStack(t, "unprobed@example.invalid")
	for i := range healthMaxProviders {
		name := fmt.Sprintf("aa-vertex-%02d", i)
		stack.Spec.Providers[name] = v1alpha1.Provider{
			Type: "vertex", Project: new("saved-project"), Location: new("us-east5"),
			ServeAllModels: new(true), ModelBlocklist: []string{"anthropic/claude-sonnet-4-6"},
		}
		stack.Keys[name] = stack.Keys["claude"]
	}
	disabled := stack.Spec.Providers["claude"]
	disabled.ServeAllModels = new(false)
	stack.Spec.Providers["claude"] = disabled
	stack.Spec.Providers["new-openai"] = v1alpha1.Provider{Type: "openai", ServeAllModels: new(true)}
	stack.Keys["new-openai"] = "new-openai-key"
	var calls atomic.Int32
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.URL.Host != "api.openai.com" {
			t.Error("ineligible Vertex provider was probed")
			return nil, errors.New("unexpected probe")
		}
		return listingResponse(200, `{"data":[{"id":"open-model"}]}`), nil
	})
	ctx := WithStackCatalog(callerContext(t, gatewayauth.CatalogAccounts), stack)
	rows, err := NewStackCatalogLister(transport, outbound.CustomEndpoints{}).ListModels(ctx)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(rows, func(row catalog.ModelInfo) bool { return row.ID == "new-openai/open-model" }))
	assert.EqualValues(t, 1, calls.Load())
}
