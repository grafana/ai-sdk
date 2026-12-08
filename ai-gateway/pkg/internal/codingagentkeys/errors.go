package codingagentkeys

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

// Errors a caller can act on. Every other error is a failure of Grafana.
var (
	// ErrUnsupported reports that keys cannot be issued: the Gateway has no
	// Grafana credentials for them, or Grafana has no role assignment API.
	ErrUnsupported = errors.New("codingagentkeys: key issuance is unsupported")
	// ErrNotConfigured is [ErrUnsupported] without Grafana credentials.
	ErrNotConfigured = fmt.Errorf("%w: the Gateway has no Grafana credentials for it", ErrUnsupported)
	// ErrNoRoleAssignment is [ErrUnsupported] on a Grafana without the role
	// assignment API, such as Grafana OSS.
	ErrNoRoleAssignment = fmt.Errorf("%w: this Grafana cannot assign roles to service accounts", ErrUnsupported)
	// ErrInvalidUser reports a user UID Grafana cannot have issued.
	ErrInvalidUser = errors.New("codingagentkeys: the user UID is invalid")
	// ErrInvalidExpiry reports an expiry outside the allowed range.
	ErrInvalidExpiry = errors.New("codingagentkeys: invalid expiry")
	// ErrKeyLimit reports that the user has the most live keys.
	ErrKeyLimit = errors.New("codingagentkeys: too many live keys")
	// ErrKeyNotFound reports that the user has no such key.
	ErrKeyNotFound = errors.New("codingagentkeys: key not found")
	// ErrAccountUnusable reports a service account that cannot be used for
	// keys: one that fails its checks, for example because an administrator
	// changed its basic role or disabled it, or one whose name Grafana
	// refuses because another account has the same login.
	ErrAccountUnusable = errors.New("codingagentkeys: the user's service account cannot be used")
)

// failure is how one error reaches a user and a log: the closed class a log
// names, and the HTTP answer.
type failure struct {
	class   string
	status  int
	typ     errorType
	message string
	reason  CreationReason
}

// classify maps an error to its failure. It is the one place an error becomes a
// log class and a response, so the two never disagree.
func classify(err error) failure {
	switch {
	case errors.Is(err, ErrNotConfigured):
		return failure{class: "unsupported", status: http.StatusNotImplemented, typ: errorUnsupported, reason: ReasonNotConfigured,
			message: "coding-agent keys are not enabled on this Gateway; create a service account token manually"}
	case errors.Is(err, ErrNoRoleAssignment):
		return failure{class: "unsupported", status: http.StatusNotImplemented, typ: errorUnsupported, reason: ReasonNoRoleAssignment,
			message: "this Grafana cannot assign roles to service accounts; create a service account token manually"}
	case errors.Is(err, grafanaapi.ErrNamespace):
		return failure{class: "namespace", status: http.StatusForbidden, typ: errorForbidden,
			message: "coding-agent keys are not available to this caller in this namespace"}
	case errors.Is(err, ErrInvalidUser):
		return failure{class: "invalid", status: http.StatusForbidden, typ: errorForbidden,
			message: "coding-agent keys are not available to this caller in this namespace"}
	case errors.Is(err, ErrInvalidExpiry):
		return failure{class: "invalid", status: http.StatusBadRequest, typ: errorInvalidRequest,
			message: "expiresInDays must be a whole number of days within the maximum"}
	case errors.Is(err, ErrKeyLimit):
		return failure{class: "key_limit", status: http.StatusConflict, typ: errorKeyLimit,
			message: "too many live keys; revoke one first"}
	case errors.Is(err, ErrKeyNotFound):
		return failure{class: "not_found", status: http.StatusNotFound, typ: errorNotFound, message: "no such key"}
	case errors.Is(err, ErrAccountUnusable):
		return failure{class: "account_unusable", status: http.StatusConflict, typ: errorAccountUnusable,
			message: "your service account for keys cannot be used because an administrator changed or disabled it, or another account conflicts with its name; ask an administrator to check it"}
	case errors.Is(err, grafanaapi.ErrExpiryRefused):
		return failure{class: "expiry_refused", status: http.StatusBadRequest, typ: errorExpiryRefused,
			message: "Grafana refused the key's expiry: " + strings.TrimPrefix(err.Error(), grafanaapi.ErrExpiryRefused.Error()+": ")}
	case errors.Is(err, grafanaapi.ErrUnauthorized), errors.Is(err, grafanaapi.ErrForbidden):
		return failure{class: "grafana_denied", status: http.StatusBadGateway, typ: errorGrafanaDenied,
			message: "Grafana refused the Gateway's own account; ask an administrator to check its permissions"}
	default:
		return failure{class: "grafana_unavailable", status: http.StatusBadGateway, typ: errorGrafana,
			message: "Grafana could not complete the request"}
	}
}
