package codingagentkeys

import (
	"errors"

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
	return &failure{status: status, cause: err}
}
