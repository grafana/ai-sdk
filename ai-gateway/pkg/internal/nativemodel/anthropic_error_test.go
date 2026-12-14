package nativemodel

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRestoreAnthropicResponseLimit_CancellationTakesPrecedence(t *testing.T) {
	for _, reason := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(reason.Error(), func(t *testing.T) {
			err := fmt.Errorf("anthropic: %w", reason)
			assert.Same(t, err, restoreAnthropicResponseLimit(err, true))
		})
	}
}
