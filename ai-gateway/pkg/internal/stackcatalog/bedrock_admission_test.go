package stackcatalog

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
)

func TestValidator_BedrockCredentialLifecycle(t *testing.T) {
	const owned = "inline-aws"
	inline := func(raw resource.RawSecureValue) resource.InlineSecureValues {
		return resource.InlineSecureValues{"aws": {Create: raw}}
	}
	keep := resource.InlineSecureValues{"aws": named(owned)}
	aws := bedrockSpec()
	openai := bedrockSpec()
	openai.Providers["aws"] = v1alpha1.Provider{Type: "openai"}
	vertex := v1alpha1.Spec{Providers: map[string]v1alpha1.Provider{
		"aws": {Type: "vertex", Project: new("saved-project"), Location: new("global")},
	}, Models: map[string]v1alpha1.Model{}}
	storedAWS, storedOpenAI, storedVertex := catalog(aws, keep), catalog(openai, keep), catalog(vertex, keep)
	for _, tc := range []struct {
		name     string
		spec     v1alpha1.Spec
		previous *v1alpha1.ModelCatalog
		secure   resource.InlineSecureValues
		wantErr  string
	}{
		{"create", aws, nil, inline(bedrockPair), ""},
		{"create with name", aws, nil, keep, "must not reference a secret by name"},
		{"create with bearer", aws, nil, inline(sentinel), "secure.aws.create must contain a Bedrock SigV4 credential bundle"},
		{"keep by omission", aws, storedAWS, nil, ""},
		{"keep by name", aws, storedAWS, keep, ""},
		{"keep another name", aws, storedAWS, resource.InlineSecureValues{"aws": named("foreign-reference")}, "must not reference a secret by name"},
		{"rotate", aws, storedAWS, inline(bedrockSession), ""},
		{"remove credential only", aws, storedAWS, resource.InlineSecureValues{"aws": removed()}, "requires the secure value secure.aws"},
		{"switch into bedrock retaining old", aws, storedOpenAI, nil, "secure.aws.create is required"},
		{"switch into bedrock with new", aws, storedOpenAI, inline(bedrockPair), ""},
		{"switch out of bedrock retaining name", openai, storedAWS, keep, "secure.aws.create is required"},
		{"switch out of bedrock with new", openai, storedAWS, inline(sentinel), ""},
		{"switch from vertex to bedrock retaining old", aws, storedVertex, nil, "secure.aws.create is required"},
		{"switch from vertex to bedrock with new", aws, storedVertex, inline(bedrockPair), ""},
		{"switch from bedrock to vertex retaining name", vertex, storedAWS, keep, "secure.aws.create is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: catalog(tc.spec, tc.secure)}
			if tc.previous != nil {
				request.Action, request.OldObject = resource.AdmissionActionUpdate, tc.previous
			}
			err := Validator{}.Validate(t.Context(), &request)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
			assert.True(t, apierrors.IsBadRequest(err))
			assert.NotContains(t, err.Error(), sentinel)
			assert.NotContains(t, err.Error(), "foreign-reference")
		})
	}
}
