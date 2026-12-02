package stackcatalog

import (
	"context"
	"fmt"
	"maps"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

// Validator is the ModelCatalog admission validator. It refuses invalid
// creates and updates with a 400 error whose message never contains a
// secure value.
type Validator struct {
	// Endpoints are the custom endpoints a catalog may use.
	Endpoints outbound.CustomEndpoints
}

// Validate checks the resulting secure key set and any new inline Bedrock
// bundle. Kept values are not decrypted.
func (validator Validator) Validate(_ context.Context, request *app.AdmissionRequest) error {
	catalog, ok := request.Object.(*v1alpha1.ModelCatalog)
	if !ok {
		return apierrors.NewBadRequest("modelcatalog: the admission object is not a ModelCatalog")
	}
	var stored resource.InlineSecureValues
	var previousProviders map[string]v1alpha1.Provider
	if request.Action == resource.AdmissionActionUpdate {
		previous, ok := request.OldObject.(*v1alpha1.ModelCatalog)
		if !ok {
			return apierrors.NewBadRequest("modelcatalog: the stored object is not a ModelCatalog")
		}
		stored = previous.Secure
		previousProviders = previous.Spec.Providers
	}
	keys, err := expectedSecureKeys(stored, catalog.Secure)
	if err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	if _, err := Parse(catalog.Spec, keys, validator.Endpoints); err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	for _, name := range slices.Sorted(maps.Keys(catalog.Spec.Providers)) {
		isBedrock := catalog.Spec.Providers[name].Type == providerBedrock
		wasBedrock := previousProviders[name].Type == providerBedrock
		value := catalog.Secure[name].Create
		if value.IsZero() {
			if _, kept := stored[name]; kept && wasBedrock != isBedrock {
				return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s.create is required when changing to or from bedrock", securePath(name)))
			}
			continue
		}
		if isBedrock {
			if _, err := ParseBedrockCredentials(value); err != nil {
				return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s.create %s", securePath(name), err))
			}
		}
	}
	return nil
}

// expectedSecureKeys predicts the secure keys Grafana will store for the
// object. Grafana's storage does the actual merge after admission (apistore
// prepareSecureValues): it keeps keys the update omits, applies remove, and
// turns create into a stored secret. This check refuses a name unless it
// repeats the name stored under the same key. Any other name references a
// secret this provider in this catalog does not own.
func expectedSecureKeys(stored, incoming resource.InlineSecureValues) ([]string, error) {
	keys := make(map[string]struct{}, len(stored)+len(incoming))
	for key := range stored {
		keys[key] = struct{}{}
	}
	for _, key := range slices.Sorted(maps.Keys(incoming)) {
		value := incoming[key]
		create, name := !value.Create.IsZero(), value.Name != ""
		switch {
		case value.Remove && (create || name), create && name:
			return nil, fmt.Errorf("modelcatalog: %s must set only one of create, name or remove", securePath(key))
		case value.Remove:
			delete(keys, key)
		case create:
			keys[key] = struct{}{}
		case name:
			if stored[key].Name != value.Name {
				return nil, fmt.Errorf("modelcatalog: %s must not reference a secret by name; set create with the key instead", securePath(key))
			}
			keys[key] = struct{}{}
		default:
			return nil, fmt.Errorf("modelcatalog: %s must set create, name or remove", securePath(key))
		}
	}
	return slices.Collect(maps.Keys(keys)), nil
}
