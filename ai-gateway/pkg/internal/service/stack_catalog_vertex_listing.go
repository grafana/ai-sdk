package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/stackcatalog"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	vertexPublisherEndpoint = "https://aiplatform.googleapis.com/v1beta1/publishers/anthropic/models"
	vertexPublisherPrefix   = "publishers/anthropic/models/"
	vertexCloudScope        = "https://www.googleapis.com/auth/cloud-platform"
	vertexListingPageSize   = "100"
	vertexListingPages      = 3
	vertexDiscoveryHint     = "Anthropic publisher listing; project access not checked"
)

func vertexDiscoveryIDs(location string) []string {
	switch location {
	case "global":
		return []string{"claude-opus-4-7", "claude-sonnet-4-6"}
	case "us", "eu":
		return []string{"claude-opus-4-7"}
	case "us-east5", "europe-west1", "asia-southeast1":
		return []string{"claude-sonnet-4-6"}
	default:
		return nil
	}
}

type probeRoundTrip func(*http.Request) (*http.Response, error)

func (f probeRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func (c *CatalogHealthChecker) vertexListingToken(ctx context.Context, provider config.Provider, key string) (string, []string, HealthStatus) {
	account, fields, err := stackcatalog.ResolveVertex(provider, key)
	if err != nil {
		return "", nil, HealthNotChecked
	}
	jwt, err := google.JWTConfigFromJSON([]byte(account.ServiceAccountKey), vertexCloudScope)
	if err != nil {
		return "", nil, HealthNotChecked
	}
	status := HealthNotChecked
	client := &http.Client{
		Transport: probeRoundTrip(func(req *http.Request) (*http.Response, error) {
			resp, err := c.transport.RoundTrip(req.WithContext(ctx))
			status = vertexListingHTTPStatus(resp, err)
			return resp, err
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	token, err := jwt.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client)).Token()
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, HealthUnreachable
		}
		var rejected *oauth2.RetrieveError
		if errors.As(err, &rejected) && rejected.Response.StatusCode == http.StatusBadRequest {
			var payload struct {
				Code string `json:"error"`
			}
			if json.Unmarshal(rejected.Body, &payload) == nil && (payload.Code == "invalid_grant" || payload.Code == "invalid_client") {
				return "", nil, HealthInvalidKey
			}
		}
		if status == HealthOK {
			status = HealthRefused
		}
		return "", nil, status
	}
	if token.AccessToken == "" || strings.ContainsFunc(token.AccessToken, unsafeListingRune) {
		return "", nil, HealthRefused
	}
	return token.AccessToken, fields, HealthOK
}

type vertexPublisherPage struct {
	Models []struct {
		Name string `json:"name"`
	} `json:"publisherModels"`
	Next string `json:"nextPageToken"`
}

func vertexListingHTTPStatus(resp *http.Response, err error) HealthStatus {
	switch {
	case err != nil || resp == nil || resp.StatusCode >= http.StatusInternalServerError:
		return HealthUnreachable
	case resp.StatusCode == http.StatusUnauthorized:
		return HealthInvalidKey
	case resp.StatusCode != http.StatusOK:
		return HealthRefused
	default:
		return HealthOK
	}
}

func unsafeListingRune(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }

func (c *CatalogHealthChecker) vertexPublisherPage(ctx context.Context, token, cursor string) (vertexPublisherPage, HealthStatus) {
	var page vertexPublisherPage
	if ctx.Err() != nil {
		return page, HealthUnreachable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, vertexPublisherEndpoint, nil)
	if err != nil {
		return page, HealthRefused
	}
	query := url.Values{"pageSize": {vertexListingPageSize}}
	if cursor != "" {
		query.Set("pageToken", cursor)
	}
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return page, HealthUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	if status := vertexListingHTTPStatus(resp, nil); status != HealthOK {
		return page, status
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, listingResponseBytes+1))
	if err != nil {
		return page, HealthUnreachable
	}
	if len(body) > listingResponseBytes {
		return page, HealthNotChecked
	}
	if json.Unmarshal(body, &page) != nil || page.Models == nil {
		return page, HealthRefused
	}
	for _, row := range page.Models {
		if row.Name == "" {
			return page, HealthRefused
		}
	}
	return page, HealthOK
}

func (c *CatalogHealthChecker) vertexHealth(ctx context.Context, provider config.Provider, key string) providerHealth {
	ctx, cancel := context.WithTimeout(ctx, listingProviderTimeout)
	defer cancel()
	token, _, status := c.vertexListingToken(ctx, provider, key)
	if status == HealthOK {
		_, status = c.vertexPublisherPage(ctx, token, "")
	}
	return providerHealth{status: status}
}

func (c *CatalogHealthChecker) vertexInventory(ctx context.Context, provider config.Provider, key string, containsKey func(string) bool) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, listingProviderTimeout)
	defer cancel()
	wanted := vertexDiscoveryIDs(provider.Location)
	if len(wanted) == 0 {
		return nil, false
	}
	token, fields, status := c.vertexListingToken(ctx, provider, key)
	if status != HealthOK {
		return nil, false
	}
	containsCredential := listingKeyMatcher(append(fields, token))
	seen := make(map[string]struct{}, vertexListingPages)
	ids := make([]string, 0, len(wanted))
	var cursor string
	for range vertexListingPages {
		page, outcome := c.vertexPublisherPage(ctx, token, cursor)
		if outcome != HealthOK {
			slices.Sort(ids)
			return ids, false
		}
		for _, row := range page.Models {
			id, anthropic := strings.CutPrefix(row.Name, vertexPublisherPrefix)
			if anthropic && slices.Contains(wanted, id) && !slices.Contains(ids, id) &&
				!containsKey(row.Name) && !containsCredential(row.Name) {
				ids = append(ids, id)
			}
		}
		cursor = page.Next
		if len(ids) == len(wanted) || cursor == "" || len(cursor) > listingCursorBytes ||
			strings.ContainsFunc(cursor, unsafeListingRune) || containsKey(cursor) || containsCredential(cursor) ||
			(strings.HasPrefix(cursor, "eyJ") && strings.Count(cursor, ".") == 2) {
			break
		}
		if _, repeated := seen[cursor]; repeated {
			break
		}
		seen[cursor] = struct{}{}
	}
	slices.Sort(ids)
	return ids, ctx.Err() == nil
}
