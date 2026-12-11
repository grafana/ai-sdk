package responses

import (
	"encoding/json"
	"net/http"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
)

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Param   any    `json:"param"`
	Code    string `json:"code"`
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

func errorFor(status int) apiError {
	code, typ, message := "internal_error", "server_error", "internal error"
	switch status {
	case 400:
		code, typ, message = "invalid_request", "invalid_request_error", "invalid or unsupported request"
	case 401:
		code, typ, message = "invalid_api_key", "authentication_error", "authentication failed"
	case 403:
		code, typ, message = "permission_denied", "permission_error", "permission denied"
	case 404:
		code, typ, message = "model_not_found", "invalid_request_error", "model or route not found"
	case 405:
		code, typ, message = "method_not_allowed", "invalid_request_error", "method not allowed"
	case 413:
		code, typ, message = "request_too_large", "invalid_request_error", "request too large"
	case 415:
		code, typ, message = "unsupported_media_type", "invalid_request_error", "JSON content type required"
	case 424:
		code, message = "failed_dependency", "upstream dependency failed"
	case 429:
		code, typ, message = "rate_limit_exceeded", "rate_limit_error", "rate limit exceeded"
	case 499:
		code, message = "canceled", "request canceled"
	case 502:
		code, message = "upstream_error", "upstream failure"
	case 503:
		code, message = "unavailable", "service unavailable"
	case 504:
		code, message = "timeout", "request timed out"
	}
	return apiError{message, typ, nil, code}
}

// WriteError writes a fixed Responses error envelope for host-owned route and
// auth failures. An unlisted status becomes 500.
func WriteError(w http.ResponseWriter, status int) { writeError(w, status, "") }

func writeError(w http.ResponseWriter, status int, param string) {
	switch status {
	case 400, 401, 403, 404, 405, 413, 415, 424, 429, 499, 500, 502, 503, 504:
	default:
		status = 500
	}
	apiErr := errorFor(status)
	if param != "" {
		apiErr.Param = param
	}
	b, _ := json.Marshal(errorEnvelope{apiErr})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// writeClientModeError writes the fixed refusal for a request shape the codec
// does not support, which tells an operator why the request failed without
// echoing any of it.
func writeClientModeError(w http.ResponseWriter) {
	b, _ := json.Marshal(errorEnvelope{apiError{"client request mode is not supported", "invalid_request_error", nil, "unsupported_client_mode"}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(400)
	_, _ = w.Write(b)
}

func categoryStatus(category execution.Category) int {
	switch category {
	case execution.CategoryInvalidRequest, execution.CategoryBYOKCredentials, execution.CategoryBYOKSelector, execution.CategoryGatewayControl:
		return 400
	case execution.CategoryPermission:
		return 403
	case execution.CategoryModelNotFound:
		return 404
	case execution.CategoryFailedDependency, execution.CategoryCatalogConfiguration:
		return 424
	case execution.CategoryRateLimit:
		return 429
	case execution.CategoryCancellation:
		return 499
	case execution.CategoryUpstream, execution.CategoryProviderStream:
		return 502
	case execution.CategoryOverload, execution.CategoryUnavailable:
		return 503
	case execution.CategoryTimeout:
		return 504
	default:
		return 500
	}
}

// HostErrorWriter writes fixed Responses documents for host failures.
type HostErrorWriter struct{}

// NewHostErrorWriter constructs a fixed-document host error writer.
func NewHostErrorWriter() *HostErrorWriter { return &HostErrorWriter{} }

// WriteHostError writes the fixed document for category.
func (*HostErrorWriter) WriteHostError(w http.ResponseWriter, category host.ErrorCategory) {
	status := 500
	switch category {
	case host.ErrorPermission:
		status = 403
	case host.ErrorBYOKDiscovery:
		status = 400
	case host.ErrorCatalogConfiguration:
		status = 424
	}
	WriteError(w, status)
}
