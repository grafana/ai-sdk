package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/app"
)

const manifestPath = "../../../../src/app-sdk-manifest.json"

func TestManifestVersion(t *testing.T) {
	served, err := manifestVersion(manifestPath)
	require.NoError(t, err)
	kinds := served.Kinds
	require.Len(t, kinds, 2)
	for i, want := range []struct{ kind, plural string }{{"ModelCatalog", "ModelCatalogs"}, {"Middleware", "Middlewares"}} {
		assert.Equal(t, want.kind, kinds[i].Kind)
		assert.Equal(t, want.plural, kinds[i].Plural)
		require.NotNil(t, kinds[i].Admission)
		assert.True(t, kinds[i].Admission.SupportsAnyValidation())
		assert.Equal(t, []app.AdmissionOperation{app.AdmissionOperationCreate, app.AdmissionOperationUpdate}, kinds[i].Admission.Validation.Operations)
	}

	none, err := manifestVersion("")
	require.NoError(t, err)
	assert.Empty(t, none.Kinds)
}

func TestLongRunningOperations(t *testing.T) {
	served, err := manifestVersion(manifestPath)
	require.NoError(t, err)
	marked, err := longRunningOperations(served)
	require.NoError(t, err)
	root := "/apis/" + group + "/" + version
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/namespaces/team/language-model", true},
		{http.MethodPost, "/namespaces/team/modelcatalogs/default/v1/messages?query=value", true},
		{http.MethodGet, "/namespaces/team/language-model", false},
		{http.MethodPost, "/namespaces/team/modelcatalogs/default/available-models", false},
		{http.MethodPost, "/namespaces/team/modelcatalogs/default/v1/messages/extra", false},
		{http.MethodPost, "/language-model", false},
	} {
		assert.Equal(t, tc.want, marked(httptest.NewRequest(tc.method, root+tc.path, nil)), "%s %s", tc.method, tc.path)
	}
}
