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
	"github.com/grafana/ai-sdk/providers/anthropic"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	vertexPublisherParent   = "publishers/" + string(config.VertexPublisherAnthropic)
	vertexPublisherEndpoint = "https://aiplatform.googleapis.com/v1beta1/" + vertexPublisherParent + "/models"
	vertexPublisherPrefix   = vertexPublisherParent + "/models/"
	vertexCloudScope        = "https://www.googleapis.com/auth/cloud-platform"
	vertexListingPageSize   = "100"
	vertexListingPages      = 3
	vertexDiscoveryHint     = "Anthropic publisher listing; project access not checked"
)

func vertexInventoryModelID(model string) string {
	return string(config.VertexPublisherAnthropic) + "/" + model
}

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

type vertexOAuthBody struct {
	io.ReadCloser
	failed *bool
}

func (body vertexOAuthBody) Read(p []byte) (int, error) {
	n, err := body.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		*body.failed = true
	}
	return n, err
}

func (c *CatalogHealthChecker) vertexListingToken(ctx context.Context, provider config.Provider, key string) (string, HealthStatus) {
	if ctx.Err() != nil {
		return "", HealthNotChecked
	}
	account, _, err := stackcatalog.ResolveVertex(provider, key)
	if err != nil {
		return "", HealthNotChecked
	}
	jwt, err := google.JWTConfigFromJSON([]byte(account.ServiceAccountKey), vertexCloudScope)
	if err != nil {
		return "", HealthNotChecked
	}
	status := HealthNotChecked
	var readFailed bool
	client := &http.Client{
		Transport: probeRoundTrip(func(req *http.Request) (*http.Response, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			resp, err := c.transport.RoundTrip(req.WithContext(ctx))
			status = vertexListingHTTPStatus(resp, err)
			if status == HealthOK && resp.Body != nil {
				resp.Body = vertexOAuthBody{ReadCloser: resp.Body, failed: &readFailed}
			}
			return resp, err
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	token, err := jwt.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client)).Token()
	if ctx.Err() != nil {
		return "", HealthNotChecked
	}
	if err != nil {
		if readFailed {
			return "", HealthUnreachable
		}
		if rejected, ok := errors.AsType[*oauth2.RetrieveError](err); ok && rejected.Response.StatusCode == http.StatusBadRequest {
			var fields map[string]json.RawMessage
			var code string
			if json.Unmarshal(rejected.Body, &fields) == nil && json.Unmarshal(fields["error"], &code) == nil &&
				(code == "invalid_grant" || code == "invalid_client") {
				return "", HealthInvalidKey
			}
		}
		if status == HealthOK {
			status = HealthRefused
		}
		return "", status
	}
	if token.AccessToken == "" || strings.ContainsFunc(token.AccessToken, unsafeListingRune) {
		return "", HealthRefused
	}
	return token.AccessToken, HealthOK
}

type vertexPublisherPage struct {
	Models []json.RawMessage `json:"publisherModels"`
	Next   string            `json:"nextPageToken"`
}

func vertexPublisherName(raw json.RawMessage) string {
	var model struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &model) != nil {
		return ""
	}
	return model.Name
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

func looksLikeVertexAssertion(value string) bool {
	return strings.HasPrefix(value, "eyJ") && strings.Count(value, ".") == 2
}

func (c *CatalogHealthChecker) vertexPublisherPage(ctx context.Context, token, cursor string) (vertexPublisherPage, HealthStatus) {
	var page vertexPublisherPage
	if ctx.Err() != nil {
		return page, HealthNotChecked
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
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if ctx.Err() != nil {
		return page, HealthNotChecked
	}
	if status := vertexListingHTTPStatus(resp, err); status != HealthOK {
		return page, status
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, listingResponseBytes+1))
	if ctx.Err() != nil || len(body) > listingResponseBytes {
		return page, HealthNotChecked
	}
	if err != nil {
		return page, HealthUnreachable
	}
	var decoded *vertexPublisherPage
	if json.Unmarshal(body, &decoded) != nil || decoded == nil {
		return page, HealthRefused
	}
	return *decoded, HealthOK
}

func (c *CatalogHealthChecker) vertexHealth(ctx context.Context, provider config.Provider, key string) providerHealth {
	ctx, cancel := context.WithTimeout(ctx, listingProviderTimeout)
	defer cancel()
	token, status := c.vertexListingToken(ctx, provider, key)
	if status != HealthOK {
		return providerHealth{status: status}
	}
	page, status := c.vertexPublisherPage(ctx, token, "")
	if status == HealthOK && slices.ContainsFunc(page.Models, func(row json.RawMessage) bool {
		return vertexPublisherName(row) == ""
	}) {
		status = HealthRefused
	}
	return providerHealth{status: status}
}

func (c *CatalogHealthChecker) vertexInventory(ctx context.Context, provider config.Provider, key string, wanted []string, containsKey func(string) bool) (CatalogProviderModels, bool) {
	ctx, cancel := context.WithTimeout(ctx, listingProviderTimeout)
	defer cancel()
	result := CatalogProviderModels{ModelIDs: make([]string, 0, len(wanted))}
	token, status := c.vertexListingToken(ctx, provider, key)
	if status != HealthOK {
		result.Status = ListingStatus(status)
		return result, false
	}
	containsCredential := func(value string) bool { return containsKey(value) || strings.Contains(value, token) }
	seen := make(map[string]struct{}, vertexListingPages)
	seenIDs := make(map[string]struct{}, len(wanted))
	omitted := false
	validPage := false
	var cursor string
	for range vertexListingPages {
		page, outcome := c.vertexPublisherPage(ctx, token, cursor)
		if outcome != HealthOK {
			result.Status = ListingStatus(outcome)
			if validPage {
				result.Status = ListingPartial
			}
			slices.Sort(result.ModelIDs)
			return result, false
		}
		validPage = true
		for _, row := range page.Models {
			name := vertexPublisherName(row)
			slug, publisherRow := strings.CutPrefix(name, vertexPublisherPrefix)
			if !publisherRow || containsCredential(name) || looksLikeVertexAssertion(slug) ||
				(wanted != nil && !slices.Contains(wanted, slug)) {
				omitted = true
				continue
			}
			id := slug
			if wanted == nil {
				if config.ValidateVertexTarget(config.VertexPublisherAnthropic, slug) != nil {
					omitted = true
					continue
				}
				id = anthropic.ResolveVertexModelID(slug)
			}
			if containsCredential(id) {
				omitted = true
				continue
			}
			if _, duplicate := seenIDs[id]; duplicate {
				continue
			}
			if len(seenIDs) == maxListedModelIDs {
				omitted = true
				break
			}
			seenIDs[id] = struct{}{}
			result.ModelIDs = append(result.ModelIDs, id)
		}
		cursor = page.Next
		if (wanted != nil && len(result.ModelIDs) == len(wanted)) || len(seenIDs) == maxListedModelIDs ||
			cursor == "" || len(cursor) > listingCursorBytes ||
			strings.ContainsFunc(cursor, unsafeListingRune) || containsCredential(cursor) || looksLikeVertexAssertion(cursor) {
			break
		}
		if _, repeated := seen[cursor]; repeated {
			break
		}
		seen[cursor] = struct{}{}
	}
	result.Status = ListingOK
	if omitted || cursor != "" {
		result.Status = ListingPartial
	}
	slices.Sort(result.ModelIDs)
	return result, ctx.Err() == nil
}
