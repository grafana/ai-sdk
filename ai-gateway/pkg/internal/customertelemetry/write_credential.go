package customertelemetry

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
)

const maxWriteCredentialBytes = 16 << 10

// ErrWriteCredentialInvalid indicates the host supplied an invalid write token.
var ErrWriteCredentialInvalid = errors.New("customertelemetry: invalid write credential")

// WriteCredential holds the startup snapshot of a deployment-managed write token.
type WriteCredential struct {
	token   string
	version string
}

// NewWriteCredential snapshots the bounded write token supplied by the host.
func NewWriteCredential(value string) (*WriteCredential, error) {
	if len(value) > maxWriteCredentialBytes {
		return nil, ErrWriteCredentialInvalid
	}
	token, hasLF := strings.CutSuffix(value, "\n")
	if hasLF {
		token = strings.TrimSuffix(token, "\r")
	}
	if token == "" {
		return nil, ErrWriteCredentialInvalid
	}
	for i := range len(token) {
		if token[i] < '!' || token[i] > '~' {
			return nil, ErrWriteCredentialInvalid
		}
	}
	return &WriteCredential{token: token, version: rand.Text()}, nil
}

// Reference supplies independent trace and metric names for the dedicated CAP.
// The version is opaque, startup-scoped, and independent of the token contents.
func (c *WriteCredential) Reference(ctx context.Context, stack Stack, signal Signal) (CredentialRef, bool, error) {
	if err := ctx.Err(); err != nil {
		return CredentialRef{}, false, err
	}
	if stack.Namespace() == "" {
		return CredentialRef{}, false, ErrStack
	}
	if c == nil || c.token == "" || otlpPath(signal) == "" {
		return CredentialRef{}, false, nil
	}
	return c.reference(signal), true, nil
}

func (c *WriteCredential) reference(signal Signal) CredentialRef {
	return CredentialRef{Name: "customer-otlp-" + string(signal), Version: c.version}
}
