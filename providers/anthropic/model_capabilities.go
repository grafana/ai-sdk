package anthropic

import "github.com/grafana/ai-sdk/provider"

// LookupModelCapabilities returns the registered upstream Anthropic catalog
// metadata for the exact model ID, or a zero result and false if the ID is not
// published in that catalog. It does not classify aliases or model families
// absent from the catalog. The caller owns the returned metadata. Results do
// not imply live model availability or support in the Go request adapter.
func LookupModelCapabilities(modelID string) (provider.ModelCapabilitiesResult, bool) {
	endpoints := lookupModelEndpoints(modelID)
	if endpoints == nil {
		return provider.ModelCapabilitiesResult{}, false
	}
	return provider.ModelCapabilitiesResult{Provider: "anthropic", ModelID: modelID, Endpoints: endpoints}, true
}
