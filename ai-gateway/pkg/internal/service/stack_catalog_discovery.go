package service

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

const (
	discoveryListingTimeout = 2 * time.Second
	discoveryInventoryTTL   = 30 * time.Second
	discoveryMaxInventories = 128
)

type discoveryInventoryKey struct {
	catalog            healthCatalogID
	revision, provider string
}

type savedCatalogDiscovery struct {
	stack   StackCatalog
	checked checkedStackCatalog
}

type catalogDiscoveryProbe struct {
	name      string
	vertexIDs []string
}

type discoveryInventoryEntry struct {
	modelIDs  []string
	expiresAt time.Time
}

type catalogDiscoveryListings struct {
	checker *CatalogHealthChecker
	mu      sync.Mutex
	entries map[discoveryInventoryKey]discoveryInventoryEntry
}

func newCatalogDiscoveryListings(transport http.RoundTripper) *catalogDiscoveryListings {
	return &catalogDiscoveryListings{
		checker: NewCatalogHealthChecker(transport, outbound.CustomEndpoints{}),
		entries: make(map[discoveryInventoryKey]discoveryInventoryEntry),
	}
}

func (c *catalogDiscoveryListings) cached(key discoveryInventoryKey) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || !time.Now().Before(entry.expiresAt) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.modelIDs, true
}

func (c *catalogDiscoveryListings) remember(key discoveryInventoryKey, modelIDs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var oldest discoveryInventoryKey
	var firstExpiry time.Time
	for k, entry := range c.entries {
		if !now.Before(entry.expiresAt) {
			delete(c.entries, k)
		} else if firstExpiry.IsZero() || entry.expiresAt.Before(firstExpiry) {
			oldest, firstExpiry = k, entry.expiresAt
		}
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= discoveryMaxInventories {
		delete(c.entries, oldest)
	}
	c.entries[key] = discoveryInventoryEntry{modelIDs: modelIDs, expiresAt: now.Add(discoveryInventoryTTL)}
}

func (c *catalogDiscoveryListings) inventoryIDs(ctx context.Context, key discoveryInventoryKey, load func(context.Context) (CatalogProviderModels, bool)) []string {
	if key.revision != "" {
		if ids, ok := c.cached(key); ok {
			return ids
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	result, cacheable := load(ctx)
	if key.revision != "" && cacheable {
		c.remember(key, result.ModelIDs)
	}
	return result.ModelIDs
}

func (c *catalogDiscoveryListings) appendUnlistedModels(
	ctx context.Context, key discoveryInventoryKey, file config.File, keys []string,
	resolveProvider func(string) config.ResolvedProvider, infos []catalog.ModelInfo, saved *savedCatalogDiscovery,
) []catalog.ModelInfo {
	if len(file.Providers) == 0 {
		return infos
	}
	listed := make(map[string]struct{}, len(infos))
	for _, info := range infos {
		listed[info.ID] = struct{}{}
		for _, alias := range info.Aliases {
			listed[alias] = struct{}{}
		}
	}
	remaining := config.MaxDiscoveryModelIDs - len(listed)
	if remaining <= 0 {
		return infos
	}
	containsKey := listingKeyMatcher(keys)
	if saved != nil {
		containsKey = catalogListingKeyMatcher(saved.stack, file, keys)
	}
	probes := make([]catalogDiscoveryProbe, 0, healthMaxProviders)
	for _, name := range slices.Sorted(maps.Keys(file.Providers)) {
		p := file.Providers[name]
		if !p.ServeAllModels || containsKey(name) || containsKey(providerSlug(p.Type, p.ProviderName)) {
			continue
		}
		probe := catalogDiscoveryProbe{name: name}
		if saved != nil && p.Type == "vertex" {
			for _, id := range vertexDiscoveryIDs(p.Location) {
				selector := name + "/" + vertexInventoryModelID(id)
				if _, shadowed := listed[selector]; !shadowed &&
					!containsKey(selector) && !containsKey(vertexPublisherPrefix+id) &&
					file.AllowsStackUnlistedModel(name, config.VertexPublisherAnthropic, id) {
					probe.vertexIDs = append(probe.vertexIDs, id)
				}
			}
			if len(probe.vertexIDs) == 0 {
				continue
			}
		} else if p.Type == "bedrock" {
			if saved == nil || !saved.checked.bedrock[name].HasKeys() {
				continue
			}
		} else if !supportsCatalogListing(p.Type) {
			continue
		}
		probes = append(probes, probe)
		if len(probes) == healthMaxProviders {
			break
		}
	}

	inventories := c.inventories(ctx, key, probes, func(ctx context.Context, probe catalogDiscoveryProbe) (CatalogProviderModels, bool) {
		if saved != nil {
			return c.checker.inventoryFor(ctx, saved.stack, saved.checked, probe.name, probe.vertexIDs, containsKey)
		}
		return c.checker.inventory(ctx, resolveProvider(probe.name), containsKey)
	})
	for i, inventory := range inventories {
		probe := probes[i]
		for _, model := range inventory {
			selector := probe.name + "/" + model
			var candidate catalog.ConfiguredCandidate
			var allowed bool
			var description string
			if len(probe.vertexIDs) > 0 {
				selector = probe.name + "/" + vertexInventoryModelID(model)
				if !slices.Contains(probe.vertexIDs, model) {
					continue
				}
				candidate, allowed = savedUnlistedCandidate(file, probe.name, config.VertexPublisherAnthropic, model)
				description = vertexDiscoveryHint
			} else if saved != nil {
				candidate, allowed = savedUnlistedCandidate(file, probe.name, "", model)
			} else {
				candidate, allowed = unlistedCandidate(file, probe.name, model)
			}
			if _, shadowed := listed[selector]; !allowed || shadowed || containsKey(selector) {
				continue
			}
			infos = append(infos, catalog.ModelInfo{ID: selector, Name: model, Description: description, Candidates: []catalog.ConfiguredCandidate{candidate}})
			remaining--
			if remaining == 0 {
				return infos
			}
		}
	}
	return infos
}

func (c *catalogDiscoveryListings) inventories(
	ctx context.Context, key discoveryInventoryKey, probes []catalogDiscoveryProbe,
	load func(context.Context, catalogDiscoveryProbe) (CatalogProviderModels, bool),
) [][]string {
	inventories := make([][]string, len(probes))
	var missing []int
	for i, probe := range probes {
		providerKey := key
		providerKey.provider = probe.name
		if key.revision != "" {
			if ids, cached := c.cached(providerKey); cached {
				inventories[i] = ids
				continue
			}
		}
		missing = append(missing, i)
	}
	if len(missing) == 0 || !c.checker.admit(key.catalog) {
		return inventories
	}
	defer c.checker.release(key.catalog)
	ctx, cancel := context.WithTimeout(ctx, discoveryListingTimeout)
	defer cancel()

	var workers sync.WaitGroup
	for worker := range min(healthProviderWorkers, len(missing)) {
		workers.Go(func() {
			for offset := worker; offset < len(missing) && ctx.Err() == nil; offset += healthProviderWorkers {
				i := missing[offset]
				providerKey := key
				probe := probes[i]
				providerKey.provider = probe.name
				inventories[i] = c.inventoryIDs(ctx, providerKey, func(ctx context.Context) (CatalogProviderModels, bool) {
					return load(ctx, probe)
				})
			}
		})
	}
	workers.Wait()
	return inventories
}
