package codingagentkeys

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

func TestClassify_GivesEachErrorOneClassAndOneAnswer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		class  string
		status int
		typ    errorType
		reason CreationReason
	}{
		{name: "not configured", err: ErrNotConfigured, class: "unsupported", status: http.StatusNotImplemented, typ: errorUnsupported, reason: ReasonNotConfigured},
		{name: "no role assignment", err: ErrNoRoleAssignment, class: "unsupported", status: http.StatusNotImplemented, typ: errorUnsupported, reason: ReasonNoRoleAssignment},
		{name: "a namespace the credentials do not serve", err: grafanaapi.ErrNamespace, class: "namespace", status: http.StatusForbidden, typ: errorForbidden},
		{name: "an invalid user", err: ErrInvalidUser, class: "invalid", status: http.StatusForbidden, typ: errorForbidden},
		{name: "an invalid expiry", err: ErrInvalidExpiry, class: "invalid", status: http.StatusBadRequest, typ: errorInvalidRequest},
		{name: "the key cap", err: ErrKeyLimit, class: "key_limit", status: http.StatusConflict, typ: errorKeyLimit},
		{name: "a key that is not the user's", err: ErrKeyNotFound, class: "not_found", status: http.StatusNotFound, typ: errorNotFound},
		{name: "an unusable account", err: ErrAccountUnusable, class: "account_unusable", status: http.StatusConflict, typ: errorAccountUnusable},
		{name: "Grafana refusing the expiry", err: fmt.Errorf("%w: too long", grafanaapi.ErrExpiryRefused), class: "expiry_refused", status: http.StatusBadRequest, typ: errorExpiryRefused},
		{name: "Grafana not accepting the credentials", err: fmt.Errorf("%w: message", grafanaapi.ErrUnauthorized), class: "grafana_denied", status: http.StatusBadGateway, typ: errorGrafanaDenied},
		{name: "Grafana refusing a permission", err: grafanaapi.ErrForbidden, class: "grafana_denied", status: http.StatusBadGateway, typ: errorGrafanaDenied},
		{name: "Grafana without an object", err: grafanaapi.ErrNotFound, class: "grafana_unavailable", status: http.StatusBadGateway, typ: errorGrafana},
		{name: "any other failure", err: assert.AnError, class: "grafana_unavailable", status: http.StatusBadGateway, typ: errorGrafana},
		{name: "a wrapped sentinel", err: fmt.Errorf("context: %w", ErrKeyLimit), class: "key_limit", status: http.StatusConflict, typ: errorKeyLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classify(tc.err)
			assert.Equal(t, tc.class, got.class)
			assert.Equal(t, tc.status, got.status)
			assert.Equal(t, tc.typ, got.typ)
			assert.Equal(t, tc.reason, got.reason)
			assert.NotEmpty(t, got.message)
		})
	}
	t.Run("the expiry refusal relays Grafana's message and nothing else", func(t *testing.T) {
		err := fmt.Errorf("%w: %s", grafanaapi.ErrExpiryRefused, "Number of seconds before expiration should be set")
		assert.Equal(t, "Grafana refused the key's expiry: Number of seconds before expiration should be set", classify(err).message)
	})
	t.Run("a Grafana message is not relayed in any other answer", func(t *testing.T) {
		for _, err := range []error{
			fmt.Errorf("%w: private detail", grafanaapi.ErrForbidden),
			fmt.Errorf("%w: private detail", grafanaapi.ErrNotFound),
			fmt.Errorf("private detail: %w", assert.AnError),
		} {
			assert.NotContains(t, classify(err).message, "private")
		}
	})
}
