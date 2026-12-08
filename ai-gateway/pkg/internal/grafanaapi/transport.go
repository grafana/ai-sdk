package grafanaapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-openapi/runtime"
	httptransport "github.com/go-openapi/runtime/client"
	"github.com/go-openapi/strfmt"
	gclient "github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-openapi-client-go/client/access_control"
	"github.com/grafana/grafana-openapi-client-go/models"
)

var errResponseTooLarge = errors.New("the response is too large")

type namespaceKey struct{}

func withNamespace(ctx context.Context, namespace string) context.Context {
	return context.WithValue(ctx, namespaceKey{}, namespace)
}

func namespaceOf(ctx context.Context) string {
	namespace, _ := ctx.Value(namespaceKey{}).(string)
	return namespace
}

// newAPI returns the generated client for the Grafana API at baseURL, which
// sends every request through a transport that authenticates it first. The
// HTTP client never follows a redirect and has a timeout.
func newAPI(baseURL string, httpClient *http.Client, authenticate func(*http.Request) error) (*gclient.GrafanaHTTPAPI, error) {
	canonical, err := ValidateURL(baseURL)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(canonical)
	if err != nil {
		return nil, errors.New("grafanaapi: the URL is invalid")
	}
	guarded := noRedirects(httpClient)
	next := guarded.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	guarded.Transport = &transport{next: next, authenticate: authenticate}

	// The runtime decodes the base path and parses it again as part of a request
	// URL, so the path's escapes go through one more round.
	basePath := url.URL{Path: path.Join(parsed.EscapedPath(), "api")}
	api := httptransport.NewWithClient(parsed.Host, basePath.EscapedPath(), []string{parsed.Scheme}, guarded)
	// The runtime dumps whole responses, which carry the token a creation
	// returns, when the DEBUG or SWAGGER_DEBUG environment variable is set.
	api.Debug = false
	return gclient.New(api, nil, strfmt.Default), nil
}

// transport authenticates each request and bounds the response. The generated
// client picks its decoder by Content-Type and decodes a refusal into a JSON
// document, so the transport answers every request as JSON, whatever Grafana, or
// a proxy in front of it, said: a body that is not JSON is a failure to decode,
// and a refusal in plain text keeps its status and short message.
type transport struct {
	next         http.RoundTripper
	authenticate func(*http.Request) error
}

func (t *transport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	if err := t.authenticate(request); err != nil {
		return nil, err
	}
	response, err := t.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return refusalDocument(response), nil
	}
	response.Body = &limitedBody{ReadCloser: response.Body, left: maxResponseBytes}
	response.Header.Set("Content-Type", runtime.JSONMime)
	return response, nil
}

// limitedBody fails, rather than truncates, a body that is longer than the
// limit.
type limitedBody struct {
	io.ReadCloser
	left int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		var extra [1]byte
		n, err := b.ReadCloser.Read(extra[:])
		if n > 0 {
			return 0, errResponseTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

// refusalDocument replaces the body of a response that is not a success with
// {"message": ...}, holding the short plain text Grafana gave, if any.
func refusalDocument(response *http.Response) *http.Response {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	_ = response.Body.Close()
	message := errorMessage(raw)
	document, _ := json.Marshal(models.ErrorResponseBody{Message: &message})
	response.Body = io.NopCloser(bytes.NewReader(document))
	response.ContentLength = int64(len(document))
	response.Header.Set("Content-Type", runtime.JSONMime)
	response.Header.Del("Content-Length")
	response.Header.Del("Content-Encoding")
	return response
}

// errorMessage is Grafana's short message: the message of a JSON error
// document, or a short plain-text body, which is how Grafana, or a proxy in
// front of it, words some refusals. Markup and control characters are never a
// message, whichever way it is worded.
func errorMessage(raw []byte) string {
	var parsed struct {
		Message string `json:"message"`
	}
	message := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &parsed) == nil {
		message = strings.TrimSpace(parsed.Message)
	}
	if !isPlainText(message) {
		return ""
	}
	if len(message) > maxErrorMessageBytes {
		message = strings.ToValidUTF8(message[:maxErrorMessageBytes], "")
	}
	return message
}

func isPlainText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool { return r == '<' || unicode.IsControl(r) })
}

// statusOnly makes an operation succeed on any success status without
// decoding the body, and leaves the generated reader to the failures.
func statusOnly(operation *runtime.ClientOperation) {
	failures := operation.Reader
	operation.Reader = runtime.ClientResponseReaderFunc(func(response runtime.ClientResponse, consumer runtime.Consumer) (any, error) {
		if response.Code() >= http.StatusOK && response.Code() < http.StatusMultipleChoices {
			return access_control.NewGetAccessControlStatusOK(), nil
		}
		return failures.ReadResponse(response, consumer)
	})
}

// refusal maps a refusal Grafana words in its message to an error, or returns
// nil when it is none the caller knows.
type refusal func(status int, message string) error

func refusedAsExisting(status int, message string) error {
	if status == http.StatusConflict || (status == http.StatusBadRequest && strings.Contains(strings.ToLower(message), "already exists")) {
		return wrap(ErrAlreadyExists, message)
	}
	return nil
}

func refusedExpiry(status int, message string) error {
	if status == http.StatusBadRequest && strings.Contains(strings.ToLower(message), "expiration") {
		return wrap(ErrExpiryRefused, message)
	}
	return nil
}

func wrap(sentinel error, message string) error {
	if message == "" {
		return sentinel
	}
	return fmt.Errorf("%w: %s", sentinel, message)
}

// mapError describes a failure of the generated client: a refusal by its
// status and Grafana's short message, wrapping the sentinel for its status or
// the caller's own for a refusal it knows by its message, and a failure to
// send the request by its cause alone, which never includes the request URL.
// Grafana's message is there only for a status the generated operation lists.
func mapError(err error, known refusal) error {
	if err == nil {
		return nil
	}
	var refused interface {
		Code() int
		GetPayload() *models.ErrorResponseBody
	}
	var unexpected *runtime.APIError
	var failed *url.Error
	switch {
	case errors.As(err, &refused):
		message := ""
		if payload := refused.GetPayload(); payload != nil {
			message = value(payload.Message)
		}
		return statusError(refused.Code(), message, known)
	case errors.As(err, &unexpected):
		return statusError(unexpected.Code, "", known)
	case errors.As(err, &failed):
		return failed.Err
	default:
		return fmt.Errorf("grafanaapi: %w", err)
	}
}

func statusError(status int, message string, known refusal) error {
	if known != nil {
		if err := known(status, message); err != nil {
			return err
		}
	}
	var sentinel error
	switch status {
	case http.StatusUnauthorized:
		sentinel = ErrUnauthorized
	case http.StatusForbidden:
		sentinel = ErrForbidden
	case http.StatusNotFound:
		sentinel = ErrNotFound
	default:
		sentinel = fmt.Errorf("grafanaapi: Grafana answered %d", status)
	}
	return wrap(sentinel, message)
}
