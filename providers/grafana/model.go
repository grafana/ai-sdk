package grafana

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

func (m *model) doRequest(ctx context.Context, opts provider.CallOptions, streaming bool) (*http.Response, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := validateCallAuthenticationHeaders(opts.Headers); err != nil {
		return nil, nil, err
	}
	body, err := encodeRequest(opts)
	if err != nil {
		return nil, nil, err
	}
	req, err := m.provider.request(ctx, http.MethodPost, "/language-model", opts.Headers)
	if err != nil {
		return nil, nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	}
	req.Header.Set("ai-language-model-id", m.id)
	req.Header.Set("ai-language-model-specification-version", "4")
	req.Header.Set("ai-language-model-streaming", strconv.FormatBool(streaming))
	resp, err := m.provider.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		retryable := true
		return nil, nil, provider.NewAPICallError(provider.APICallErrorOptions{Message: "grafana: model transport failed", Cause: err, IsRetryable: &retryable})
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		return nil, nil, readGatewayError(ctx, resp, m.provider.bufferedReadLimit)
	}
	return resp, body, nil
}

func (m *model) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	resp, requestBody, err := m.doRequest(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, transportFailure, err := readJSON(ctx, resp, m.provider.bufferedReadLimit)
	if err != nil {
		if transportFailure {
			switch {
			case ctx.Err() != nil:
				err = ctx.Err()
			case int64(len(body)) > m.provider.bufferedReadLimit:
				err = errors.New("grafana: response byte limit exceeded")
			default:
				return nil, provider.NewAPICallError(provider.APICallErrorOptions{
					Message: "grafana: unary response transport failed", StatusCode: resp.StatusCode, Cause: err, IsRetryable: &transportFailure,
				})
			}
		}
		return nil, protocolError("grafana: invalid unary response", resp.StatusCode, err)
	}
	result, err := decodeGenerate(body)
	if err != nil {
		return nil, protocolError("grafana: invalid unary result", resp.StatusCode, err)
	}
	result.Request = &provider.RequestMetadata{Body: requestBody}
	result.Response = &provider.GenerateResponse{Headers: responseHeaders(resp.Header), Body: body}
	return result, nil
}

func (m *model) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	resp, requestBody, err := m.doRequest(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "text/event-stream" {
		_ = resp.Body.Close()
		return nil, protocolError("grafana: expected SSE media type", resp.StatusCode, nil)
	}
	parts := make(chan provider.StreamPart, 64)
	go consumeStream(ctx, resp.Body, parts, opts.IncludeRawChunks)
	return &provider.StreamResult{Stream: parts, Request: &provider.RequestMetadata{Body: requestBody}, Response: &provider.ResponseHeaders{Headers: responseHeaders(resp.Header)}}, nil
}

func responseHeaders(headers http.Header) map[string]string {
	result := make(map[string]string, len(headers))
	for name, values := range headers {
		if len(values) > 0 {
			result[name] = strings.Join(values, ", ")
		}
	}
	return result
}
