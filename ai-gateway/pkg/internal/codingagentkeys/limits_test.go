package codingagentkeys

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLimits(t *testing.T) {
	assert.Equal(t, 10, maxKeys)
	assert.Equal(t, 365, maxExpiryDays)
}
