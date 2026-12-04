package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
)

const (
	maxListedModelIDs   = 512
	bedrockPickerBudget = 30 * time.Second
)

// ErrCatalogProviderNotFound reports that the checked catalog has no provider by that name.
var ErrCatalogProviderNotFound = errors.New("gateway service: catalog provider not found")

// ListingStatus is a closed outcome of a provider inventory request.
type ListingStatus string

const (
	ListingOK          ListingStatus = ListingStatus(HealthOK)
	ListingPartial     ListingStatus = ListingStatus(HealthPartial)
	ListingInvalidKey  ListingStatus = ListingStatus(HealthInvalidKey)
	ListingUnreachable ListingStatus = ListingStatus(HealthUnreachable)
	ListingRefused     ListingStatus = ListingStatus(HealthRefused)
	ListingNotChecked  ListingStatus = ListingStatus(HealthNotChecked)
)

// CatalogProviderModels contains only the listing outcome and safe model IDs.
type CatalogProviderModels struct {
	Status   ListingStatus `json:"status"`
	ModelIDs []string      `json:"modelIds"`
}

// AvailableModels lists one named provider from the checked saved catalog,
// without caching. A catalog whose custom endpoints aren't all listed is
// refused before any listing request.
func (c *CatalogHealthChecker) AvailableModels(ctx context.Context, namespace string, stack StackCatalog, provider string) (CatalogProviderModels, error) {
	file, keys, err := parseStackCatalog(stack, c.endpoints)
	if err != nil {
		return CatalogProviderModels{}, err
	}
	configured, ok := file.Providers[provider]
	if !ok {
		return CatalogProviderModels{}, ErrCatalogProviderNotFound
	}
	id := healthCatalogID{namespace, stack.Name}
	if !c.admit(id) {
		return CatalogProviderModels{}, ErrCatalogHealthBusy
	}
	defer c.release(id)

	containsKey := catalogListingKeyMatcher(stack, file.Catalog, keys)
	if configured.Type == "bedrock" {
		return c.bedrockInventory(ctx, configured.Region, file.bedrock[provider], containsKey, bedrockPickerBudget, false), nil
	}
	result, _ := c.inventoryFor(ctx, stack, file, provider, nil, containsKey)
	return result, nil
}

func (c *CatalogHealthChecker) inventoryFor(ctx context.Context, stack StackCatalog, checked checkedStackCatalog, name string, vertexIDs []string, containsKey func(string) bool) (CatalogProviderModels, bool) {
	configured := checked.Providers[name]
	switch configured.Type {
	case "bedrock":
		result := c.bedrockInventory(ctx, configured.Region, checked.bedrock[name], containsKey, listingProviderTimeout, false)
		return result, result.Status == ListingOK && ctx.Err() == nil
	case "vertex":
		return c.vertexInventory(ctx, configured, string(stack.Keys[name]), vertexIDs, containsKey)
	default:
		return c.inventory(ctx, resolveStackProvider(configured, stack, name), containsKey)
	}
}

func (c *CatalogHealthChecker) inventory(ctx context.Context, provider config.ResolvedProvider, containsKey func(string) bool) (result CatalogProviderModels, cacheable bool) {
	result = CatalogProviderModels{ModelIDs: []string{}}
	seen := make(map[string]struct{})
	omitted := false
	status, complete, failed := c.walkListing(ctx, provider, containsKey, func(page listingPage) bool {
		for _, entry := range page.Data {
			id := entry.ID
			if _, duplicate := seen[id]; duplicate {
				continue
			}
			if len(seen) == maxListedModelIDs || len(id) > config.MaxListedModelIDBytes || strings.ContainsFunc(id, unicode.IsControl) || containsKey(id) {
				omitted = true
				continue
			}
			seen[id] = struct{}{}
			result.ModelIDs = append(result.ModelIDs, id)
		}
		return len(seen) < maxListedModelIDs
	})
	result.Status = ListingStatus(status)
	if result.Status == ListingOK && (!complete || omitted) {
		result.Status = ListingPartial
	}
	slices.Sort(result.ModelIDs)
	return result, !failed
}
