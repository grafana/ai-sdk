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
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

// Validator is the ModelCatalog admission validator. It refuses invalid
// creates and updates with a 400 error whose message never contains a
// secure value.
type Validator struct {
	// Endpoints are the custom endpoints a catalog may use.
	Endpoints outbound.CustomEndpoints
}

// Validate checks the resulting secure key set and any new inline typed
// credential. Kept values are not decrypted.
func (validator Validator) Validate(_ context.Context, request *app.AdmissionRequest) error {
	catalog, ok := request.Object.(*v1alpha1.ModelCatalog)
	if !ok {
		return apierrors.NewBadRequest("modelcatalog: the admission object is not a ModelCatalog")
	}
	var previous *v1alpha1.ModelCatalog
	var stored resource.InlineSecureValues
	if request.Action == resource.AdmissionActionUpdate {
		previous, ok = request.OldObject.(*v1alpha1.ModelCatalog)
		if !ok {
			return apierrors.NewBadRequest("modelcatalog: the stored object is not a ModelCatalog")
		}
		stored = previous.Secure
	}
	keys, err := expectedSecureKeys(stored, catalog.Secure)
	if err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	parsed, err := Parse(catalog.Spec, keys, validator.Endpoints)
	if err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	for _, name := range slices.Sorted(maps.Keys(parsed.Providers)) {
		provider := parsed.Providers[name]
		inline := catalog.Secure[name]
		if previous != nil && inline.Create.IsZero() {
			old, exists := previous.Spec.Providers[name]
			if exists && (old.Type == providerVertex) != (provider.Type == providerVertex) {
				return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s.create is required when changing the provider type into or out of Vertex", securePath(name)))
			}
			if _, kept := stored[name]; kept && (old.Type == providerBedrock) != (provider.Type == providerBedrock) {
				return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s.create is required when changing to or from bedrock", securePath(name)))
			}
		}
		if provider.Type == providerBedrock {
			if !inline.Create.IsZero() {
				if _, err := ParseBedrockCredentials(inline.Create); err != nil {
					return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s.create %s", securePath(name), err))
				}
			}
			continue
		}
		if provider.Type != providerVertex || inline.Create.IsZero() {
			continue
		}
		path := securePath(name) + ".create"
		credential, err := decodeVertexCredential(inline.Create.DangerouslyExposeAndConsumeValue())
		if err != nil {
			return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s must contain a Vertex service-account credential with clientEmail and privateKey", path))
		}
		account, err := credential.account(provider)
		if err != nil || nativemodel.ValidateVertexKey(account.Project, account.Location, account.ServiceAccountKey) != nil {
			return apierrors.NewBadRequest(fmt.Sprintf("modelcatalog: %s must contain a valid Vertex service-account key", path))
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
