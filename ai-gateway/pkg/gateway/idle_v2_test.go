package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errV2Dispatched = errors.New("dispatched to v2 handler")

type v2DispatchProbe struct {
	backend.Handler
}

func (v2DispatchProbe) QueryData(context.Context, *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	return nil, errV2Dispatched
}

func (v2DispatchProbe) QueryChunkedData(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
	return errV2Dispatched
}

func (v2DispatchProbe) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return nil, errV2Dispatched
}

func (v2DispatchProbe) CallResource(context.Context, *backend.CallResourceRequest, backend.CallResourceResponseSender) error {
	return errV2Dispatched
}

func (v2DispatchProbe) SubscribeStream(context.Context, *backend.SubscribeStreamRequest) (*backend.SubscribeStreamResponse, error) {
	return nil, errV2Dispatched
}

func (v2DispatchProbe) PublishStream(context.Context, *backend.PublishStreamRequest) (*backend.PublishStreamResponse, error) {
	return nil, errV2Dispatched
}

func (v2DispatchProbe) RunStream(context.Context, *backend.RunStreamRequest, *backend.StreamSender) error {
	return errV2Dispatched
}

func (v2DispatchProbe) CollectMetrics(context.Context, *backend.CollectMetricsRequest) (*backend.CollectMetricsResult, error) {
	return nil, errV2Dispatched
}

func TestRefuseIdleV2Token(t *testing.T) {
	ctx := t.Context()
	guard := refuseIdleV2Token(v2DispatchProbe{})
	for _, tc := range []struct {
		name string
		call func(token string) error
	}{
		{name: "query data", call: func(token string) error {
			req := &backend.QueryDataRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			_, err := guard.QueryData(ctx, req)
			return err
		}},
		{name: "query chunked data", call: func(token string) error {
			req := &backend.QueryChunkedDataRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			return guard.QueryChunkedData(ctx, req, nil)
		}},
		{name: "check health", call: func(token string) error {
			req := &backend.CheckHealthRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			_, err := guard.CheckHealth(ctx, req)
			return err
		}},
		{name: "call resource", call: func(token string) error {
			req := &backend.CallResourceRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			return guard.CallResource(ctx, req, nil)
		}},
		{name: "subscribe stream", call: func(token string) error {
			req := &backend.SubscribeStreamRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			_, err := guard.SubscribeStream(ctx, req)
			return err
		}},
		{name: "publish stream", call: func(token string) error {
			req := &backend.PublishStreamRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			_, err := guard.PublishStream(ctx, req)
			return err
		}},
		{name: "run stream", call: func(token string) error {
			req := &backend.RunStreamRequest{}
			req.SetHTTPHeader(pluginauth.AccessTokenHeader, token)
			return guard.RunStream(ctx, req, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, token := range []string{"v2-token-canary", "  bEaReR v2-token-canary  ", "Bearer "} {
				err := tc.call(token)
				assert.Equal(t, codes.Unauthenticated, status.Code(err))
				assert.Equal(t, idleV2TokenMessage, status.Convert(err).Message())
			}
			assert.ErrorIs(t, tc.call(""), errV2Dispatched)
			assert.ErrorIs(t, tc.call(" \t "), errV2Dispatched)
		})
	}
	_, err := guard.CollectMetrics(ctx, &backend.CollectMetricsRequest{})
	assert.ErrorIs(t, err, errV2Dispatched)
}
