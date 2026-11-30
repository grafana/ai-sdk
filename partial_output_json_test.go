package aisdk

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalPartialJSON(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		equal      bool
	}{
		{"negative fractional alias", `-0.00120E+003`, `-1.2`, true},
		{"different signs", `-1.2`, `1.2`, false},
		{"zero with a very large exponent", `-0e+9999999999999999999999999`, `0`, true},
		{"strings are not normalized", `["1.0",1.0]`, `["1",1]`, false},
		{"number vs string", `1`, `"1e0"`, false},
		{"very large positive exponent", `10e9999999999999999999999999`, `1e10000000000000000000000000`, true},
		{"very large negative exponent", `1.0e-10000000000000000000000000`, `10e-10000000000000000000000001`, true},
		{"distinct very large exponents", `1e10000000000000000000000000`, `1e10000000000000000000000001`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := canonicalPartialJSON(json.RawMessage(tc.a))
			require.NoError(t, err)
			b, err := canonicalPartialJSON(json.RawMessage(tc.b))
			require.NoError(t, err)
			assert.Equal(t, tc.equal, a == b)
		})
	}
	t.Run("requires one complete document", func(t *testing.T) {
		_, err := canonicalPartialJSON(json.RawMessage(`1 2`))
		require.Error(t, err)
		_, err = canonicalPartialJSON(json.RawMessage("1\v"))
		require.Error(t, err)
	})
}
