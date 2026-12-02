package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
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
		{name: "listing permission", listing: 403, body: issuer + bearer, want: HealthRefused},
		{name: "rejected token", listing: 401, want: HealthInvalidKey},
		{name: "throttled listing", listing: 429, want: HealthRefused},
		{name: "listing server failure", listing: 503, want: HealthUnreachable},
		{name: "listing redirect", listing: 307, want: HealthRefused},
		{name: "malformed listing", listing: 200, body: `{"publisherModels":null}`, want: HealthRefused},
		{name: "oversize listing", listing: 200, body: strings.Repeat(" ", listingResponseBytes+1), want: HealthNotChecked},
		{name: "invalid grant", oauth: 400, body: `{"error":"invalid_grant","error_description":"` + issuer + `"}`, want: HealthInvalidKey},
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
	const sonnet = "claude/claude-sonnet-4-6"
	assert.Contains(t, ids(models), sonnet)
	assert.Contains(t, ids(models), "claude/claude-opus-4-7")
	assert.NotContains(t, ids(models), "claude/claude-sonnet-4-6@1234")
	assert.Len(t, models, len(first.Spec.Models)+2)
	body, err := (providerv4.DiscoveryProjection{}).ProjectDiscovery(models)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"modelId":"`+sonnet+`"`)
	assert.Contains(t, string(body), `"description":"`+vertexDiscoveryHint+`"`)
	for _, secret := range []string{"original", "first@example.invalid", "opaque+/%=", "publisherModels", "versionId"} {
		assert.NotContains(t, string(body), secret)
	}
	assert.Equal(t, ids(models), ids(list(first)))
	assert.EqualValues(t, 1, exchanges.Load())
	assert.EqualValues(t, 2, listings.Load())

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
		failNext, wantHint   bool
		listings, exchanges  int32
	}{
		{name: "unmapped location", location: "us-central1"},
		{name: "literal block", location: "us-east5", block: true, exchanges: 1, listings: 1},
		{name: "configured alias shadow", location: "us-east5", shadow: true, exchanges: 1, listings: 1},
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
				p.ModelBlocklist = []string{"claude-sonnet-4-6"}
			}
			stack.Spec.Providers["claude"] = p
			const selector = "claude/claude-sonnet-4-6"
			if tc.shadow {
				backup := stack.Spec.Models["balanced"]
				backup.Aliases = append(backup.Aliases, selector)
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
				return listingResponse(200, fmt.Sprintf(`{"publisherModels":[%s],"nextPageToken":%q}`, testVertexSonnetRow, tc.next)), nil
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
	assert.Equal(t, HealthUnreachable, health.Providers["claude"])
	assert.EqualValues(t, 1, oauth.Load())
	assert.Zero(t, publisher.Load())
}
