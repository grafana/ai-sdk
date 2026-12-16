package nativemodel

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRestoreAnthropicResponseReadError_CancellationTakesPrecedence(t *testing.T) {
	for _, reason := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(reason.Error(), func(t *testing.T) {
			err := fmt.Errorf("anthropic: %w", reason)
			assert.Same(t, err, restoreAnthropicResponseReadError(err, io.ErrUnexpectedEOF))
		})
	}
}
