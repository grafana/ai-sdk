package codingagentkeys

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/grafana/authlib/types"

	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

const (
	// KeyIDValue names the path value that carries a key ID.
	KeyIDValue = "id"
	// maxCreateBodyBytes bounds a create request.
	maxCreateBodyBytes = 4 << 10
)

// errorType is the closed machine-readable type of an error document.
type errorType string

const (
	errorInvalidRequest errorType = "invalid_request"
	errorForbidden      errorType = "forbidden"
	errorNotFound       errorType = "not_found"
	errorUnsupported    errorType = "unsupported"
	errorKeyLimit       errorType = "key_limit"
	errorRateLimited    errorType = "rate_limited"
	errorExpiryRefused  errorType = "expiry_refused"
	errorAccountChanged errorType = "account_unusable"
	errorGrafanaDenied  errorType = "grafana_denied"
	errorGrafana        errorType = "grafana_unavailable"
	errorInternal       errorType = "internal"
)

type errorDocument struct {
	Type    errorType      `json:"type"`
	Message string         `json:"message"`
	Reason  CreationReason `json:"reason,omitempty"`
}

type keyDocument struct {
	ID         string     `json:"id"`
	Agent      Agent      `json:"agent"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	Expired    bool       `json:"expired"`
}

func documentOf(key Key) keyDocument {
	return keyDocument{
		ID: strconv.FormatInt(key.ID, 10), Agent: key.Agent, CreatedAt: key.CreatedAt,
		LastUsedAt: key.LastUsedAt, ExpiresAt: key.ExpiresAt, Expired: key.Expired,
	}
}

type createdDocument struct {
	keyDocument
	Key            string `json:"key"`
	ServiceAccount string `json:"serviceAccount"`
}

type limitsDocument struct {
	MaxKeysPerAgent       int `json:"maxKeysPerAgent"`
	MaxExpiryDays         int `json:"maxExpiryDays"`
	MaxCreationsPerWindow int `json:"maxCreationsPerWindow"`
	CreationWindowMinutes int `json:"creationWindowMinutes"`
}

type creationDocument struct {
	Available bool           `json:"available"`
	Reason    CreationReason `json:"reason,omitempty"`
}

type listDocument struct {
	Keys     []keyDocument    `json:"keys"`
	Agents   []Agent          `json:"agents"`
	Limits   limitsDocument   `json:"limits"`
	Creation creationDocument `json:"creation"`
}

type createRequest struct {
	Agent         string `json:"agent"`
	ExpiresInDays *int   `json:"expiresInDays"`
}

// Handlers serve the key routes of a [Service] to verified users. Wrap each
// in the Gateway's access middleware with [gatewayauth.AccessPolicy.DecideUser].
type Handlers struct {
	service *Service
}

// NewHandlers returns the handlers of a service.
func NewHandlers(service *Service) Handlers { return Handlers{service: service} }

// List serves GET: the caller's keys, the agents, the limits and whether keys
// can be created.
func (h Handlers) List() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, ok := ownerOf(w, r)
		if !ok {
			return
		}
		listing, err := h.service.List(r.Context(), owner)
		if err != nil {
			writeError(w, err)
			return
		}
		keys := make([]keyDocument, len(listing.Keys))
		for i, key := range listing.Keys {
			keys[i] = documentOf(key)
		}
		limits := h.service.Limits()
		writeJSON(w, http.StatusOK, listDocument{
			Keys: keys, Agents: Agents(),
			Limits: limitsDocument{
				MaxKeysPerAgent: limits.MaxKeysPerAgent, MaxExpiryDays: limits.MaxExpiryDays(),
				MaxCreationsPerWindow: limits.MaxCreationsPerWindow, CreationWindowMinutes: int(limits.CreationWindow / time.Minute),
			},
			Creation: creationDocument{Available: listing.Creation.Available, Reason: listing.Creation.Reason},
		})
	})
}

// Create serves POST: a new key, whose secret is in this response only.
func (h Handlers) Create() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, ok := ownerOf(w, r)
		if !ok {
			return
		}
		var body createRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCreateBodyBytes)).Decode(&body); err != nil {
			writeDocument(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "the request body must be a JSON object with an agent and an optional expiresInDays"})
			return
		}
		agent, known := ParseAgent(body.Agent)
		if !known {
			writeError(w, ErrInvalidAgent)
			return
		}
		var expiresIn time.Duration
		if body.ExpiresInDays != nil {
			if *body.ExpiresInDays < 1 || *body.ExpiresInDays > h.service.Limits().MaxExpiryDays() {
				writeError(w, ErrInvalidExpiry)
				return
			}
			expiresIn = time.Duration(*body.ExpiresInDays) * day
		}
		created, err := h.service.Create(r.Context(), owner, agent, expiresIn)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, createdDocument{keyDocument: documentOf(created.Key), Key: created.Secret, ServiceAccount: created.ServiceAccount})
	})
}

// Revoke serves DELETE of one key by its ID.
func (h Handlers) Revoke() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, ok := ownerOf(w, r)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue(KeyIDValue), 10, 64)
		if err != nil || id < 1 {
			writeDocument(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "the key ID must be a positive integer"})
			return
		}
		if err := h.service.Revoke(r.Context(), owner, id); err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
}

// ownerOf returns the verified user of the request, or writes the internal
// error: a request that reaches a key handler has passed the user decision.
func ownerOf(w http.ResponseWriter, r *http.Request) (Owner, bool) {
	caller, ok := gatewayauth.CallerFromContext(r.Context())
	if ok && caller.AccountAccess() == gatewayauth.KeyManagement {
		if identityType, uid, err := types.ParseTypeID(caller.Identity); err == nil && types.IsIdentityType(identityType, types.TypeUser) {
			return Owner{Namespace: caller.Namespace, UID: uid}, true
		}
	}
	writeDocument(w, http.StatusInternalServerError, errorDocument{Type: errorInternal, Message: "the caller could not be determined"})
	return Owner{}, false
}

func writeError(w http.ResponseWriter, err error) {
	var rate *RateLimitedError
	var expiry *ExpiryRefusedError
	var status *grafanaapi.StatusError
	switch {
	case errors.Is(err, ErrNotConfigured):
		writeDocument(w, http.StatusNotImplemented, errorDocument{Type: errorUnsupported, Reason: ReasonNotConfigured, Message: "coding-agent keys are not enabled on this Gateway; create a service account token manually"})
	case errors.Is(err, ErrNoRoleAssignment):
		writeDocument(w, http.StatusNotImplemented, errorDocument{Type: errorUnsupported, Reason: ReasonNoRoleAssignment, Message: "this Grafana cannot assign roles to service accounts; create a service account token manually"})
	case errors.Is(err, ErrUnsupported):
		writeDocument(w, http.StatusNotImplemented, errorDocument{Type: errorUnsupported, Message: "coding-agent keys are unsupported; create a service account token manually"})
	case errors.Is(err, ErrNamespaceNotServed), errors.Is(err, ErrInvalidUser):
		writeDocument(w, http.StatusForbidden, errorDocument{Type: errorForbidden, Message: "coding-agent keys are not available to this caller in this namespace"})
	case errors.Is(err, ErrInvalidAgent):
		writeDocument(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "unknown coding agent"})
	case errors.Is(err, ErrInvalidExpiry):
		writeDocument(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "expiresInDays must be a whole number of days within the maximum"})
	case errors.Is(err, ErrKeyLimit):
		writeDocument(w, http.StatusConflict, errorDocument{Type: errorKeyLimit, Message: "too many live keys for this agent; revoke one first"})
	case errors.Is(err, ErrKeyNotFound):
		writeDocument(w, http.StatusNotFound, errorDocument{Type: errorNotFound, Message: "no such key"})
	case errors.Is(err, ErrAccountUnusable):
		writeDocument(w, http.StatusConflict, errorDocument{Type: errorAccountChanged, Message: "the service account for this agent was changed or disabled; ask an administrator to delete it"})
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(int(rate.RetryAfter.Seconds())+1))
		writeDocument(w, http.StatusTooManyRequests, errorDocument{Type: errorRateLimited, Message: "too many keys were created recently; try again later"})
	case errors.As(err, &expiry):
		writeDocument(w, http.StatusBadRequest, errorDocument{Type: errorExpiryRefused, Message: "Grafana refused the key's expiry: " + expiry.Message})
	case errors.As(err, &status) && (status.Status == http.StatusUnauthorized || status.Status == http.StatusForbidden):
		writeDocument(w, http.StatusBadGateway, errorDocument{Type: errorGrafanaDenied, Message: "Grafana refused the Gateway's own account; ask an administrator to check its permissions"})
	default:
		writeDocument(w, http.StatusBadGateway, errorDocument{Type: errorGrafana, Message: "Grafana could not complete the request"})
	}
}

// Errors writes the refusal of a caller who is not a user.
type Errors struct{}

var _ host.ErrorWriter = Errors{}

// WriteHostError writes the key routes' fixed document for a host failure.
func (Errors) WriteHostError(w http.ResponseWriter, category host.ErrorCategory) {
	if category == host.ErrorPermission {
		writeDocument(w, http.StatusForbidden, errorDocument{Type: errorForbidden, Message: "coding-agent keys are available to signed-in users only"})
		return
	}
	writeDocument(w, http.StatusInternalServerError, errorDocument{Type: errorInternal, Message: "the request could not be completed"})
}

func writeDocument(w http.ResponseWriter, status int, document errorDocument) {
	writeJSON(w, status, document)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
