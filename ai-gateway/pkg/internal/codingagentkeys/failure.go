package codingagentkeys

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-openapi/runtime"
)

type failure struct {
	step   string
	status int
	cause  error
}

func (e *failure) Error() string { return "coding agent keys: operation failed" }
func (e *failure) Unwrap() error { return e.cause }

func atStep(step string, err error) error {
	if f, ok := errors.AsType[*failure](err); ok && f.step != "" {
		return err
	}
	return &failure{step: step, status: upstreamStatus(err), cause: err}
}

// FailureDetails returns the safe diagnostic fields for a key operation error.
func FailureDetails(err error) (step string, status int) {
	if f, ok := errors.AsType[*failure](err); ok && f.step != "" {
		return f.step, f.status
	}
	return "unknown", upstreamStatus(err)
}

func upstreamStatus(err error) int {
	if f, ok := errors.AsType[*failure](err); ok {
		return f.status
	}
	if apiErr, ok := errors.AsType[*runtime.APIError](err); ok {
		return apiErr.Code
	}
	if coded, ok := errors.AsType[interface {
		error
		Code() int
	}](err); ok {
		return coded.Code()
	}
	return 0
}

func withStatus(err error, status int) error {
	if err == nil || status == 0 || upstreamStatus(err) != 0 {
		return err
	}
	return &failure{status: status, cause: err}
}

type responseStatusKey struct{}

func observeStatus(ctx context.Context) (context.Context, *int) {
	status := new(int)
	return context.WithValue(ctx, responseStatusKey{}, status), status
}

type statusTransport struct{ http.RoundTripper }

func (t statusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if status, ok := req.Context().Value(responseStatusKey{}).(*int); ok && resp != nil {
		*status = resp.StatusCode
	}
	return resp, err
}

func statusClient(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	transport := copy.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	copy.Transport = statusTransport{transport}
	return &copy
}
