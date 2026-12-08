package grafanaapi

import (
	"context"
	"errors"
	"fmt"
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

// transport authenticates each request and bounds the response. It leaves the
// answer as it is: the generated client decodes Grafana's JSON documents, and
// an answer that is not one, as from a proxy in front of Grafana, is a failure
// to decode.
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
	response.Body = http.MaxBytesReader(nil, response.Body, maxResponseBytes)
	return response, nil
}

// relayable is Grafana's short message as the Gateway may pass it on: markup
// and control characters are never a message, and it is cut at a bound.
func relayable(text string) string {
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool { return r == '<' || unicode.IsControl(r) }) {
		return ""
	}
	if len(text) > maxErrorMessageBytes {
		text = strings.ToValidUTF8(text[:maxErrorMessageBytes], "")
	}
	return text
}

// statusOnly makes an operation read nothing but the status: any success is a
// success, whatever its body, and any other status is a failure of that status.
func statusOnly(operation *runtime.ClientOperation) {
	operation.Reader = runtime.ClientResponseReaderFunc(func(response runtime.ClientResponse, _ runtime.Consumer) (any, error) {
		if response.Code() >= http.StatusOK && response.Code() < http.StatusMultipleChoices {
			return access_control.NewGetAccessControlStatusOK(), nil
		}
		return nil, runtime.NewAPIError(operation.ID, response, response.Code())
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
			message = relayable(value(payload.Message))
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
