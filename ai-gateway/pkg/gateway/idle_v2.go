package gateway

import (
	"context"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const idleV2TokenMessage = "plugin has no authenticator configured to verify the access token; set " + pluginauth.EnvVarGrafanaJWKSURL + " or " + pluginauth.EnvVarGrafanaJWKS

type idleV2Guard struct {
	backend.BaseHandler
}

func refuseIdleV2Token(next backend.Handler) backend.Handler {
	return idleV2Guard{BaseHandler: backend.NewBaseHandler(next)}
}

func hasV2AccessToken(req interface{ GetHTTPHeader(string) string }) bool {
	return strings.TrimSpace(req.GetHTTPHeader(pluginauth.AccessTokenHeader)) != ""
}

func (h idleV2Guard) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	if req != nil && hasV2AccessToken(req) {
		return nil, status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.QueryData(ctx, req)
}

func (h idleV2Guard) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, writer backend.ChunkedDataWriter) error {
	if req != nil && hasV2AccessToken(req) {
		return status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.QueryChunkedData(ctx, req, writer)
}

func (h idleV2Guard) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if req != nil && hasV2AccessToken(req) {
		return nil, status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.CheckHealth(ctx, req)
}

func (h idleV2Guard) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if req != nil && hasV2AccessToken(req) {
		return status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.CallResource(ctx, req, sender)
}

func (h idleV2Guard) SubscribeStream(ctx context.Context, req *backend.SubscribeStreamRequest) (*backend.SubscribeStreamResponse, error) {
	if req != nil && hasV2AccessToken(req) {
		return nil, status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.SubscribeStream(ctx, req)
}

func (h idleV2Guard) PublishStream(ctx context.Context, req *backend.PublishStreamRequest) (*backend.PublishStreamResponse, error) {
	if req != nil && hasV2AccessToken(req) {
		return nil, status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.PublishStream(ctx, req)
}

func (h idleV2Guard) RunStream(ctx context.Context, req *backend.RunStreamRequest, sender *backend.StreamSender) error {
	if req != nil && hasV2AccessToken(req) {
		return status.Error(codes.Unauthenticated, idleV2TokenMessage)
	}
	return h.BaseHandler.RunStream(ctx, req, sender)
}
