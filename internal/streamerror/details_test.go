package streamerror

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPayload_Details(t *testing.T) {
	for _, tc := range []struct {
		name, message, code string
		explicitStatus      int
		explicitRetry       *bool
		wantStatus          int
		wantRetry           bool
	}{
		{name: "exact message fallback", message: "  MoDeL Overloaded  ", wantStatus: 503, wantRetry: true},
		{name: "substring is not a signal", message: "rendering the word overloaded"},
		{name: "numeric status", message: "busy", code: `429`, wantStatus: 429, wantRetry: true},
		{name: "string status", message: "busy", code: `"429"`, wantStatus: 429, wantRetry: true},
		{name: "string must have three digits", message: "busy", code: `" 429"`},
		{name: "explicit status takes priority", message: "busy", code: `429`, explicitStatus: 400, wantStatus: 400},
		{name: "explicit retry false takes priority", message: "Overloaded", code: `429`, explicitRetry: new(false), wantStatus: 429},
		{name: "exact message retry before status retry", message: "internal server error", explicitStatus: 400, wantStatus: 400, wantRetry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Payload{Message: &tc.message, Code: json.RawMessage(tc.code)}
			require.True(t, p.Valid())
			details := p.Details(nil, tc.explicitStatus, tc.explicitRetry)
			assert.Equal(t, tc.wantStatus, details.StatusCode)
			assert.Equal(t, tc.wantRetry, details.IsRetryable)
			assert.Equal(t, p.Code, details.Code)
		})
	}
}

func TestPayload_RejectsNonScalarCode(t *testing.T) {
	for _, code := range []string{`{}`, `[]`, `true`} {
		assert.False(t, (Payload{Message: new("Overloaded"), Code: json.RawMessage(code)}).Valid())
	}
	assert.False(t, (Payload{}).Valid())
}
