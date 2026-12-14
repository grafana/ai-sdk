// Package provideroptions merges provider options with the rules of upstream
// mergeObjects: nested JSON objects merge recursively, any other override
// value replaces the base value, and the keys __proto__, constructor and
// prototype are ignored in override objects.
package provideroptions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/grafana/ai-sdk/internal/jsonmerge"
	"github.com/grafana/ai-sdk/provider"
)

// Merge deep-merges override into base and returns a new map. Only namespaces
// that are JSON objects on both sides become a merged
// [provider.RawProviderOption]; every other namespace keeps its original value.
func Merge(base, override provider.ProviderOptions) (provider.ProviderOptions, error) {
	if base == nil {
		return maps.Clone(override), nil
	}
	result := maps.Clone(base)
	for key, value := range override {
		if jsonmerge.ProtectedKey(key) {
			continue
		}
		if baseValue, ok := base[key]; ok {
			var err error
			if value, err = mergeNamespace(key, baseValue, value); err != nil {
				return nil, err
			}
		}
		result[key] = value
	}
	return result, nil
}

// MergeRaw deep-merges override into base like [Merge], but returns every
// namespace as a [provider.RawProviderOption]. When either side is nil the
// other is returned unchanged.
func MergeRaw(base, override provider.ProviderOptions) (provider.ProviderOptions, error) {
	if base == nil {
		return override, nil
	}
	if override == nil {
		return base, nil
	}

	baseObject, err := optionsObject(base)
	if err != nil {
		return nil, fmt.Errorf("marshaling base options: %w", err)
	}
	overrideObject, err := optionsObject(override)
	if err != nil {
		return nil, fmt.Errorf("marshaling override options: %w", err)
	}
	merged := jsonmerge.Objects(baseObject, overrideObject)

	result := make(provider.ProviderOptions, len(merged))
	for key, value := range merged {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("marshaling merged option %q: %w", key, err)
		}
		result[key] = provider.RawProviderOption{Key: key, Raw: raw}
	}
	return result, nil
}

func mergeNamespace(key string, base, override provider.ProviderOption) (provider.ProviderOption, error) {
	pair, err := optionsObject(provider.ProviderOptions{"base": base, "override": override})
	if err != nil {
		return nil, fmt.Errorf("marshaling option %q: %w", key, err)
	}
	merged, ok := jsonmerge.IfObjects(pair["base"], pair["override"])
	if !ok {
		return override, nil
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("marshaling merged option %q: %w", key, err)
	}
	return provider.RawProviderOption{Key: key, Raw: raw}, nil
}

func optionsObject(options provider.ProviderOptions) (map[string]any, error) {
	data, err := json.Marshal(options)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	return object, nil
}
