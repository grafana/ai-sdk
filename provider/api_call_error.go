package provider

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrUnsupportedFunctionality reports that a provider adapter rejected a
// request before any provider I/O because it contains content or settings the
// adapter cannot represent. It is distinct from [APICallError]: no call was
// made, so it carries no status code and is never retryable. Adapters wrap it
// with context using %w and callers match it with errors.Is.
//
// This mirrors the intent of the upstream UnsupportedFunctionalityError.
var ErrUnsupportedFunctionality = errors.New("provider: unsupported functionality")

// APICallError represents a failed API call to a provider. It captures HTTP
// status code, retryability, response metadata, and wraps the original cause
// for in-process error chain traversal (errors.As / errors.Is).
//
// All fields except cause are exported with JSON tags so the error round-trips
// through encoding/json. The unexported cause is preserved for in-process
// Unwrap but is not serialized; reconstructed error attribution should use
// Message, StatusCode, and ResponseBody instead.
//
// This mirrors the upstream TypeScript APICallError from @ai-sdk/provider.
type APICallError struct {
	Message           string              `json:"message"`
	StatusCode        int                 `json:"statusCode"`
	URL               string              `json:"url,omitempty"`
	RequestBodyValues json.RawMessage     `json:"requestBodyValues,omitempty"`
	ResponseHeaders   map[string][]string `json:"responseHeaders,omitempty"`
	ResponseBody      string              `json:"responseBody,omitempty"`
	// IsRetryable reports whether the provider considers the failure eligible
	// for a fresh call. It does not make replaying an established stream safe;
	// callers must separately ensure no output or effects escaped the attempt.
	IsRetryable bool                `json:"isRetryable"`
	Data        json.RawMessage     `json:"data,omitempty"`
	Stream      *StreamErrorDetails `json:"stream,omitempty"`

	// cause is the in-process underlying error. It is not serialized to JSON
	// because Go errors are not generally serializable. Reconstructed errors
	// from JSON have a nil cause.
	cause error
}

// StreamErrorOrigin distinguishes a native error event from a local stream failure.
// Origin alone does not determine whether the stream can continue.
type StreamErrorOrigin string

const (
	StreamErrorProvider  StreamErrorOrigin = "provider"
	StreamErrorDecode    StreamErrorOrigin = "decode"
	StreamErrorTransport StreamErrorOrigin = "transport"
)

// StreamErrorDetails carries normalized diagnostics for an in-band failure.
// For provider events, Code is a JSON string or number, zero StatusCode means
// unknown, and Data is the provider-selected payload. Call-level fields on
// APICallError remain independent of this event metadata.
type StreamErrorDetails struct {
	Origin      StreamErrorOrigin `json:"origin"`
	Message     string            `json:"message,omitempty"`
	Type        *string           `json:"type,omitempty"`
	Code        json.RawMessage   `json:"code,omitempty"`
	StatusCode  int               `json:"statusCode,omitempty"`
	IsRetryable bool              `json:"isRetryable"`
	Data        json.RawMessage   `json:"data,omitempty"`
}

var _ error = (*APICallError)(nil)

func (e *APICallError) Error() string {
	return fmt.Sprintf("aisdk: API call error (status %d): %s", e.StatusCode, e.Message)
}

func (e *APICallError) Unwrap() error {
	return e.cause
}

// APICallErrorOptions configures how an APICallError is created. IsRetryable
// is a *bool so that nil means "auto-compute from StatusCode".
type APICallErrorOptions struct {
	Message           string
	URL               string
	RequestBodyValues json.RawMessage
	StatusCode        int
	ResponseHeaders   map[string][]string
	ResponseBody      string
	IsRetryable       *bool
	Data              json.RawMessage
	Stream            *StreamErrorDetails
	Cause             error
}

// NewAPICallError creates an APICallError. When opts.IsRetryable is nil,
// retryability is inferred from the status code: 408, 409, 429, and >= 500
// are retryable; everything else is not.
func NewAPICallError(opts APICallErrorOptions) *APICallError {
	retryable := false
	if opts.IsRetryable != nil {
		retryable = *opts.IsRetryable
	} else {
		retryable = opts.StatusCode == 408 ||
			opts.StatusCode == 409 ||
			opts.StatusCode == 429 ||
			opts.StatusCode >= 500
	}

	return &APICallError{
		Message:           opts.Message,
		StatusCode:        opts.StatusCode,
		URL:               opts.URL,
		RequestBodyValues: opts.RequestBodyValues,
		ResponseHeaders:   opts.ResponseHeaders,
		ResponseBody:      opts.ResponseBody,
		IsRetryable:       retryable,
		Data:              opts.Data,
		Stream:            opts.Stream,
		cause:             opts.Cause,
	}
}
