package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
)

const (
	bedrockFoundationPath = "/foundation-models"
	bedrockProfilesPath   = "/inference-profiles"
	bedrockProfilePages   = 2
	bedrockProfileLimit   = "100"
	bedrockEmptySHA256    = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

type bedrockListingPage struct {
	Models   []json.RawMessage `json:"modelSummaries"`
	Profiles []json.RawMessage `json:"inferenceProfileSummaries"`
	Next     json.RawMessage   `json:"nextToken"`
}

type bedrockListingRow struct {
	ModelID    json.RawMessage `json:"modelId"`
	ModelARN   json.RawMessage `json:"modelArn"`
	ProfileID  json.RawMessage `json:"inferenceProfileId"`
	ProfileARN json.RawMessage `json:"inferenceProfileArn"`
}

func (c *CatalogHealthChecker) bedrockInventory(ctx context.Context, region string, cred aws.Credentials, matchesKey func(string) bool, budget time.Duration, targetless bool) CatalogProviderModels {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	result := CatalogProviderModels{Status: ListingNotChecked, ModelIDs: []string{}}
	if !config.ValidBedrockRegion(region) || !cred.HasKeys() {
		return result
	}

	var signedValues []string
	containsSecret := func(value string) bool {
		return matchesKey(value) || slices.ContainsFunc(signedValues, func(secret string) bool { return strings.Contains(value, secret) })
	}
	seen := make(map[string]struct{})
	incomplete := false
	collect := func(raw json.RawMessage, arnKind func(string) bool, arn bool) {
		var id string
		if json.Unmarshal(raw, &id) != nil || len(id) > config.MaxListedModelIDBytes || !config.ValidBedrockTarget(id) || containsSecret(id) ||
			(arn && !arnKind(id)) || (!arn && strings.HasPrefix(id, "arn:")) {
			incomplete = true
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		if len(seen) >= maxListedModelIDs {
			incomplete = true
			return
		}
		seen[id] = struct{}{}
		result.ModelIDs = append(result.ModelIDs, id)
	}
	accept := func(rows []json.RawMessage, foundation bool) {
		for _, raw := range rows {
			var row bedrockListingRow
			if json.Unmarshal(raw, &row) != nil {
				incomplete = true
				continue
			}
			if foundation {
				collect(row.ModelID, nil, false)
				collect(row.ModelARN, func(id string) bool { return strings.Contains(id, ":foundation-model/") }, true)
			} else {
				collect(row.ProfileID, nil, false)
				collect(row.ProfileARN, func(id string) bool {
					return strings.Contains(id, ":inference-profile/") || strings.Contains(id, ":application-inference-profile/")
				}, true)
			}
		}
	}

	foundation, foundationStatus := c.bedrockListingPage(ctx, region, cred, true, "", &signedValues)
	if foundationStatus == HealthOK {
		accept(foundation.Models, true)
	}
	var profileAccepted, profileComplete bool
	profileStatus := HealthNotChecked
	var cursor string
	seenCursors := make(map[string]struct{}, bedrockProfilePages)
	for range bedrockProfilePages {
		var page bedrockListingPage
		page, profileStatus = c.bedrockListingPage(ctx, region, cred, false, cursor, &signedValues)
		if profileStatus != HealthOK {
			break
		}
		profileAccepted = true
		accept(page.Profiles, false)
		if len(page.Next) == 0 || bytes.Equal(page.Next, []byte("null")) {
			profileComplete = true
			break
		}
		cursor = ""
		if targetless || len(seen) == maxListedModelIDs || json.Unmarshal(page.Next, &cursor) != nil || !safeBedrockCursor(cursor) || containsSecret(cursor) {
			break
		}
		if _, repeated := seenCursors[cursor]; repeated {
			break
		}
		seenCursors[cursor] = struct{}{}
	}

	slices.Sort(result.ModelIDs)
	switch {
	case foundationStatus == HealthOK && profileComplete && !incomplete:
		result.Status = ListingOK
	case foundationStatus == HealthOK || profileAccepted:
		result.Status = ListingPartial
	default:
		for _, status := range []HealthStatus{HealthInvalidKey, HealthRefused, HealthUnreachable, HealthNotChecked} {
			if status == foundationStatus || status == profileStatus {
				result.Status = ListingStatus(status)
				break
			}
		}
	}
	return result
}

func (c *CatalogHealthChecker) bedrockHealth(ctx context.Context, region string, cred aws.Credentials, targets map[string]struct{}, containsKey func(string) bool) providerHealth {
	inventory := c.bedrockInventory(ctx, region, cred, containsKey, listingProviderTimeout, len(targets) == 0)
	found := make(map[string]struct{})
	for _, id := range inventory.ModelIDs {
		if _, wanted := targets[id]; wanted {
			found[id] = struct{}{}
		}
	}
	return providerHealth{status: HealthStatus(inventory.Status), found: found, complete: inventory.Status == ListingOK}
}

func bedrockListingForms(values []string) []string {
	forms := make([]string, 0, 4*len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		escaped, _ := json.Marshal(value)
		forms = append(forms, value, url.QueryEscape(value), url.PathEscape(value), string(escaped[1:len(escaped)-1]))
	}
	return forms
}

func safeBedrockCursor(cursor string) bool {
	return cursor != "" && len(cursor) <= listingCursorBytes && !strings.Contains(cursor, "://") && !strings.HasPrefix(cursor, "//") &&
		!strings.ContainsFunc(cursor, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func (c *CatalogHealthChecker) bedrockListingPage(ctx context.Context, region string, cred aws.Credentials, foundation bool, cursor string, signedValues *[]string) (bedrockListingPage, HealthStatus) {
	var page bedrockListingPage
	if ctx.Err() != nil {
		return page, HealthNotChecked
	}
	path, query := bedrockProfilesPath, url.Values{"maxResults": {bedrockProfileLimit}}
	if foundation {
		path, query = bedrockFoundationPath, url.Values{"byOutputModality": {"TEXT"}}
	} else if cursor != "" {
		query.Set("nextToken", cursor)
	}
	endpoint := url.URL{Scheme: "https", Host: nativemodel.BedrockControlPlaneAuthority(region), Path: path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return page, HealthRefused
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Amz-Content-Sha256", bedrockEmptySHA256)
	if err := v4.NewSigner().SignHTTP(ctx, cred, req, bedrockEmptySHA256, "bedrock", region, c.now()); err != nil {
		return page, HealthRefused
	}
	auth := req.Header.Get("Authorization")
	_, signature, _ := strings.Cut(auth, "Signature=")
	*signedValues = append(*signedValues, bedrockListingForms([]string{auth, signature, req.Header.Get("X-Amz-Security-Token")})...)

	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return page, HealthUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return page, HealthInvalidKey
	case resp.StatusCode >= http.StatusInternalServerError:
		return page, HealthUnreachable
	case resp.StatusCode != http.StatusOK:
		return page, HealthRefused
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, listingResponseBytes+1))
	if err != nil || ctx.Err() != nil {
		return page, HealthUnreachable
	}
	if len(body) > listingResponseBytes {
		return page, HealthNotChecked
	}
	if !utf8.Valid(body) || json.Unmarshal(body, &page) != nil || (foundation && page.Models == nil) || (!foundation && page.Profiles == nil) {
		return page, HealthRefused
	}
	return page, HealthOK
}
