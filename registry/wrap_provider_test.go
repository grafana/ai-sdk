package registry

import (
	"context"
	"testing"

	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWrapProvider(t *testing.T) {
	var calls []string
	record := func(name string) middleware.Middleware {
		return middleware.Middleware{
			TransformParams: func(_ context.Context, in middleware.TransformParamsInput) (provider.CallOptions, error) {
				calls = append(calls, name)
				return in.Params, nil
			},
		}
	}
	base := &mockProvider{models: map[string]provider.LanguageModel{"m": &mockModel{providerName: "p", modelID: "m"}}}

	t.Run("WrapsEachModelInOrder", func(t *testing.T) {
		calls = nil
		model, err := WrapProvider(base, record("first"), record("second")).LanguageModel("m")
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{})
		require.NoError(t, err)
		assert.Equal(t, []string{"first", "second"}, calls)
	})

	t.Run("RunsInsideRegistryMiddleware", func(t *testing.T) {
		calls = nil
		reg := NewProviderRegistry(
			map[string]Provider{"p": WrapProvider(base, record("provider"))},
			WithLanguageModelMiddleware(record("registry")),
		)
		model, err := reg.LanguageModel("p:m")
		require.NoError(t, err)

		_, err = model.DoGenerate(t.Context(), provider.CallOptions{})
		require.NoError(t, err)
		assert.Equal(t, []string{"registry", "provider"}, calls)
	})

	t.Run("PassesErrorsThrough", func(t *testing.T) {
		_, err := WrapProvider(base, record("first")).LanguageModel("missing")
		assert.Equal(t, ErrNoSuchModel, err)
	})
}
