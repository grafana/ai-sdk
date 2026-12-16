package responses

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
)

func TestHostErrorWriter_Categories(t *testing.T) {
	tests := []struct {
		name     string
		category host.ErrorCategory
		status   int
		code     string
	}{
		{"permission", host.ErrorPermission, 403, "permission_denied"},
		{"byok discovery", host.ErrorBYOKDiscovery, 400, "invalid_request"},
		{"catalog configuration", host.ErrorCatalogConfiguration, 424, "failed_dependency"},
		{"internal", host.ErrorInternal, 500, "internal_error"},
		{"unknown", host.ErrorCategory(255), 500, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NewHostErrorWriter().WriteHostError(rec, tt.category)
			assert.Equal(t, tt.status, rec.Code)
			var env errorEnvelope
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
			assert.Equal(t, tt.code, env.Error.Code)
		})
	}
}
