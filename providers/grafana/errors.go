package grafana

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grafana/ai-sdk/provider"
)

// GatewayErrorCategory identifies a registered public Gateway failure category.
type GatewayErrorCategory string

const (
	// GatewayAuthentication means the Gateway rejected authentication.
	GatewayAuthentication GatewayErrorCategory = "authentication_error"
	// GatewayForbidden means the caller lacks permission.
	GatewayForbidden GatewayErrorCategory = "forbidden"
	// GatewayInvalidRequest means the request is invalid or unsupported.
	GatewayInvalidRequest GatewayErrorCategory = "invalid_request_error"
	// GatewayModelNotFound means the public model is unavailable.
	GatewayModelNotFound GatewayErrorCategory = "model_not_found"
	// GatewayRateLimit means the service's request limit was reached.
	GatewayRateLimit GatewayErrorCategory = "rate_limit_exceeded"
	// GatewayFailedDependency means a prerequisite failed.
	GatewayFailedDependency GatewayErrorCategory = "failed_dependency"
	// GatewayInternalServer means execution failed inside the Gateway.
	GatewayInternalServer GatewayErrorCategory = "internal_server_error"
)

// GatewayError exposes the public Gateway error and wraps the SDK API error.
type GatewayError struct {
	Category    GatewayErrorCategory
	Code        string
	Message     string
	StatusCode  int
	IsRetryable bool
	cause       *provider.APICallError
}

func (e *GatewayError) Error() string { return "grafana: " + e.Message }

// Unwrap exposes the bounded provider error for SDK retry/error handling.
func (e *GatewayError) Unwrap() error { return e.cause }

type wireError struct {
	Message *string               `json:"message"`
	Type    *GatewayErrorCategory `json:"type"`
	Code    *string               `json:"code"`
}

func readGatewayError(ctx context.Context, resp *http.Response, limit int64) error {
	body, _, err := readJSON(ctx, resp, limit)
	if err != nil {
		return protocolError("grafana: invalid Gateway error response", resp.StatusCode, err)
	}
	var envelope struct {
		Error *wireError `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return protocolError("grafana: invalid Gateway error envelope", resp.StatusCode, err)
	}
	var grafana struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	// body already decoded into envelope, so an error here only means a non-string message, left empty.
	_ = json.Unmarshal(body, &grafana)
	if grafana.Error == nil {
		message := "grafana: error from Grafana, not the Gateway"
		if validPublicText(grafana.Message) {
			message += ": " + grafana.Message
		}
		apiErr := protocolError(message, resp.StatusCode, nil)
		apiErr.ResponseBody = string(body)
		return apiErr
	}
	return mapGatewayError(envelope.Error, resp.StatusCode, string(body), body)
}

const statusLessStreamErrorCode = "provider_error"

func (value *wireError) validPublicFields() bool {
	return value != nil && value.Type != nil && value.Code != nil && value.Message != nil && validPublicText(*value.Message)
}

func mapGatewayError(value *wireError, status int, responseBody string, data json.RawMessage) error {
	if !value.validPublicFields() || !registeredError(*value.Type, *value.Code, status) {
		return protocolError("grafana: invalid Gateway error fields", status, nil)
	}
	cause := provider.NewAPICallError(provider.APICallErrorOptions{Message: *value.Message, StatusCode: status, ResponseBody: responseBody, Data: data})
	return &GatewayError{Category: *value.Type, Code: *value.Code, Message: *value.Message, StatusCode: status, IsRetryable: cause.IsRetryable, cause: cause}
}

type wireStreamError struct {
	wireError
	StatusCode *int            `json:"statusCode"`
	Retryable  *bool           `json:"retryable"`
	Data       json.RawMessage `json:"data"`
}

func decodeStreamError(data []byte) (*provider.APICallError, error) {
	var envelope struct {
		Error *wireStreamError `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, err
	}
	value := envelope.Error
	if value == nil {
		return nil, protocolError("grafana: missing stream error", 0, nil)
	}
	status := 0
	if value.StatusCode != nil {
		status = *value.StatusCode
	}
	if value.Retryable == nil {
		return nil, protocolError("grafana: missing stream error retryability", status, nil)
	}
	if value.StatusCode == nil {
		return decodeStatusLessStreamError(value)
	}
	gateway, ok := mapGatewayError(&value.wireError, status, "", value.Data).(*GatewayError)
	if !ok || gateway.IsRetryable != *value.Retryable {
		return nil, protocolError("grafana: invalid stream error fields", status, nil)
	}
	return gateway.cause, nil
}

func decodeStatusLessStreamError(value *wireStreamError) (*provider.APICallError, error) {
	if !value.validPublicFields() || *value.Type != GatewayInternalServer || *value.Code != statusLessStreamErrorCode || *value.Retryable {
		return nil, protocolError("grafana: invalid stream error fields", 0, nil)
	}
	retryable := false
	return provider.NewAPICallError(provider.APICallErrorOptions{Message: *value.Message, IsRetryable: &retryable, Data: value.Data}), nil
}

func registeredError(category GatewayErrorCategory, code string, status int) bool {
	switch category {
	case GatewayInvalidRequest:
		return status == 400 && code == "invalid_request"
	case GatewayAuthentication:
		return status == 401 && code == "authentication_error"
	case GatewayForbidden:
		return status == 403 && code == "forbidden"
	case GatewayModelNotFound:
		return status == 404 && code == "model_not_found"
	case GatewayRateLimit:
		return status == 429 && code == "rate_limit_exceeded"
	case GatewayFailedDependency:
		return status == 424 && code == "failed_dependency"
	case GatewayInternalServer:
		return status == 500 && code == "internal_error" || status == 502 && code == "upstream_error" || status == 503 && code == "overloaded" || status == 503 && code == "unavailable" || status == 504 && code == "timeout" || status == 499 && code == "canceled"
	}
	return false
}
