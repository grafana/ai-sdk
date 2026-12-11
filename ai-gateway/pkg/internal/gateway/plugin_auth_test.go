package gateway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func checkConfiguredPluginHealth(t *testing.T, ctx context.Context, process *platformhost.PluginProcess, token string) {
	t.Helper()
	for _, tc := range []struct {
		name      string
		namespace string
		token     string
		wantCode  codes.Code
	}{
		{name: "verified", namespace: testNamespace, token: "Bearer " + token, wantCode: codes.OK},
		{name: "unverifiable", namespace: testNamespace, token: "invalid-health-token", wantCode: codes.Unauthenticated},
		{name: "out of scope", namespace: "stacks-2", token: token, wantCode: codes.PermissionDenied},
	} {
		t.Run("v2 health "+tc.name, func(t *testing.T) {
			health, message, err := process.CheckHealthWithToken(ctx, tc.namespace, tc.token)
			assert.Equal(t, tc.wantCode, status.Code(err))
			if tc.wantCode == codes.OK {
				assert.Equal(t, "OK", health)
				assert.Equal(t, "ok", message)
			} else {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), tc.token)
				assert.Empty(t, health)
			}
		})
	}
}

func checkPluginV3TokenRefusals(t *testing.T, ctx context.Context, host *platformhost.Host, process *platformhost.PluginProcess, idle bool) {
	t.Helper()
	wrongNamespace, err := host.ServiceToken(testInternalService, "stacks-2")
	require.NoError(t, err)
	client := process.BareRouteClient()
	cfg := host.Config()
	admissionRequest := pluginv3.AdmissionReviewRequest_builder{
		Operation: new(pluginv3.AdmissionReviewRequest_OPERATION_CREATE),
		Kind:      pluginv3.GroupVersionKind_builder{Group: new(cfg.Group), Version: new(cfg.Version), Kind: new("ModelCatalog")}.Build(),
		ObjectBytes: []byte(`{"apiVersion":"aigateway.ext.grafana.app/v1alpha1","kind":"ModelCatalog",` +
			`"metadata":{"name":"default","namespace":"` + testNamespace + `"},"spec":{}}`),
	}.Build()
	for _, tc := range []struct {
		name     string
		token    string
		wantCode codes.Code
	}{
		{name: "missing", wantCode: codes.Unauthenticated},
		{name: "unverifiable", token: "invalid-v3-token", wantCode: codes.Unauthenticated},
		{name: "out of scope", token: wrongNamespace, wantCode: codes.PermissionDenied},
	} {
		t.Run("v3 route and admission "+tc.name, func(t *testing.T) {
			callCtx := ctx
			if tc.token != "" {
				callCtx = metadata.AppendToOutgoingContext(callCtx, pluginauth.AccessTokenMetadataKey, tc.token)
			}
			wantCode := tc.wantCode
			if idle {
				wantCode = codes.FailedPrecondition
			}
			stream, err := client.CallRoute(callCtx, pluginv3.CallRouteRequest_builder{
				Group:     new(cfg.Group),
				Version:   new(cfg.Version),
				Namespace: new(testNamespace),
				Path:      new("/language-model"),
				Method:    new(http.MethodPost),
				Url:       new(strings.Replace(RoutePrefix(), "{namespace}", testNamespace, 1) + "/language-model"),
				Body:      []byte(unaryBody),
				Headers: map[string]*pluginv3.StringList{
					"Content-Type":                        pluginv3.StringList_builder{Values: []string{"application/json"}}.Build(),
					providerv4.HeaderModelID:              pluginv3.StringList_builder{Values: []string{"public"}}.Build(),
					providerv4.HeaderSpecificationVersion: pluginv3.StringList_builder{Values: []string{providerv4.SpecificationVersion}}.Build(),
					providerv4.HeaderStreaming:            pluginv3.StringList_builder{Values: []string{"true"}}.Build(),
				},
			}.Build())
			require.NoError(t, err)
			part, err := stream.Recv()
			assert.Nil(t, part)
			assert.Equal(t, wantCode, status.Code(err))

			admission, err := client.AdmissionReview(callCtx, admissionRequest)
			assert.Nil(t, admission)
			assert.Equal(t, wantCode, status.Code(err))
		})
	}
	if !idle {
		t.Run("v3 verified token reaches admission validator", func(t *testing.T) {
			token, err := host.ServiceToken(testInternalService, testNamespace)
			require.NoError(t, err)
			callCtx := metadata.AppendToOutgoingContext(ctx, pluginauth.AccessTokenMetadataKey, token)
			admission, err := client.AdmissionReview(callCtx, admissionRequest)
			require.NoError(t, err)
			require.NotNil(t, admission.GetError())
			assert.False(t, admission.GetAllowed())
			assert.EqualValues(t, http.StatusBadRequest, admission.GetError().GetCode())
			assert.Contains(t, admission.GetError().GetMessage(), "at least one provider is required")
		})
	}
}
