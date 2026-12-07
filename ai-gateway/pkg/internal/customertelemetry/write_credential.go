package customertelemetry

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"strings"
)

const maxWriteCredentialBytes = 16 << 10

var (
	// ErrWriteCredentialUnavailable indicates the configured file could not be read.
	ErrWriteCredentialUnavailable = errors.New("customertelemetry: write credential file unavailable")
	// ErrWriteCredentialInvalid indicates the file did not contain a single bounded token.
	ErrWriteCredentialInvalid = errors.New("customertelemetry: invalid write credential file")
)

// WriteCredential holds the startup snapshot of a deployment-managed write token.
type WriteCredential struct {
	token   string
	version string
}

// LoadWriteCredential reads a regular file, including a mounted Secret symlink.
// One trailing LF or CRLF is accepted. Other whitespace and control bytes are invalid.
func LoadWriteCredential(path string) (*WriteCredential, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrWriteCredentialUnavailable
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, ErrWriteCredentialUnavailable
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxWriteCredentialBytes+1))
	if err != nil {
		return nil, ErrWriteCredentialUnavailable
	}
	token := strings.TrimSuffix(string(data), "\n")
	if len(token) != len(data) {
		token = strings.TrimSuffix(token, "\r")
	}
	if len(data) > maxWriteCredentialBytes || len(token) == 0 {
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
