package gateway

import (
	"fmt"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
)

func validateUnreferencedVertexKeys(file config.File, providers map[string]config.ResolvedProvider) error {
	referenced := make(map[string]bool)
	for _, route := range file.Models {
		referenced[route.Primary.Provider] = true
		for _, candidate := range route.Fallback {
			referenced[candidate.Provider] = true
		}
	}
	for name, provider := range providers {
		if referenced[name] || provider.Vertex == nil || provider.Vertex.Auth != config.VertexServiceAccount {
			continue
		}
		if err := nativemodel.ValidateVertexKey(provider.Vertex.Project, provider.Vertex.Location, provider.Vertex.ServiceAccountKey); err != nil {
			return fmt.Errorf("gateway: validating Vertex provider %q service-account key failed", name)
		}
	}
	return nil
}
