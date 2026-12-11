package platformhost

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type healthWireProbe struct {
	pluginv2.DiagnosticsClient
	wire []byte
}

func (probe *healthWireProbe) CheckHealth(_ context.Context, request *pluginv2.CheckHealthRequest, _ ...grpc.CallOption) (*pluginv2.CheckHealthResponse, error) {
	wire, err := proto.Marshal(request)
	probe.wire = wire
	return &pluginv2.CheckHealthResponse{Status: pluginv2.CheckHealthResponse_OK, Message: "ok"}, err
}

func TestCheckHealthWithToken_ForwardsToken(t *testing.T) {
	probe := &healthWireProbe{}
	process := &PluginProcess{host: &Host{config: Config{PluginID: testPluginID}}, diagnostics: probe}
	const token = "Bearer synthetic-access-token"
	_, _, err := process.CheckHealthWithToken(t.Context(), testNamespace, token)
	require.NoError(t, err)

	wire := &pluginv2.CheckHealthRequest{}
	require.NoError(t, proto.Unmarshal(probe.wire, wire))
	request := backend.FromProto().CheckHealthRequest(wire)
	assert.Equal(t, token, request.GetHTTPHeader(pluginauth.AccessTokenHeader))
	assert.Equal(t, testNamespace, request.PluginContext.Namespace)
	assert.Equal(t, testPluginID, request.PluginContext.PluginID)
}
