package codingagentkeys

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/grafana/authlib/types"

	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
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
	errorInvalidRequest  errorType = "invalid_request"
	errorForbidden       errorType = "forbidden"
	errorNotFound        errorType = "not_found"
	errorUnsupported     errorType = "unsupported"
	errorKeyLimit        errorType = "key_limit"
	errorExpiryRefused   errorType = "expiry_refused"
	errorAccountUnusable errorType = "account_unusable"
	errorGrafanaDenied   errorType = "grafana_denied"
	errorGrafana         errorType = "grafana_unavailable"
	errorInternal        errorType = "internal"
)

type errorDocument struct {
	Type    errorType      `json:"type"`
	Message string         `json:"message"`
	Reason  CreationReason `json:"reason,omitempty"`
}

type keyDocument struct {
	ID         string     `json:"id"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	Expired    bool       `json:"expired"`
}

func documentOf(key Key) keyDocument {
	return keyDocument{
		ID: strconv.FormatInt(key.ID, 10), CreatedAt: key.CreatedAt,
		LastUsedAt: key.LastUsedAt, ExpiresAt: key.ExpiresAt, Expired: key.Expired,
	}
}

type createdDocument struct {
	keyDocument
	Key            string `json:"key"`
	ServiceAccount string `json:"serviceAccount"`
}

type limitsDocument struct {
	MaxKeys       int `json:"maxKeys"`
	MaxExpiryDays int `json:"maxExpiryDays"`
}

type listDocument struct {
	Keys     []keyDocument  `json:"keys"`
	Limits   limitsDocument `json:"limits"`
	Creation Creation       `json:"creation"`
}

type createRequest struct {
	ExpiresInDays *int `json:"expiresInDays"`
}

// Handlers serve the key routes of a [Service] to verified users. Wrap each
// in the Gateway's access middleware with [gatewayauth.AccessPolicy.DecideUser].
type Handlers struct {
	service *Service
}

// NewHandlers returns the handlers of a service.
func NewHandlers(service *Service) Handlers { return Handlers{service: service} }

// List serves GET: the caller's keys, the limits and whether keys can be
// created.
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
		writeJSON(w, http.StatusOK, listDocument{
			Keys:     keys,
			Limits:   limitsDocument{MaxKeys: maxKeys, MaxExpiryDays: maxExpiryDays},
			Creation: listing.Creation,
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
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, errorDocument{Type: errorInvalidRequest, Message: "the request body must be application/json"})
			return
		}
		body, ok := readCreateRequest(w, r)
		if !ok {
			return
		}
		var expiresIn time.Duration
		if body.ExpiresInDays != nil {
			if *body.ExpiresInDays < 1 || *body.ExpiresInDays > maxExpiryDays {
				writeError(w, ErrInvalidExpiry)
				return
			}
			expiresIn = time.Duration(*body.ExpiresInDays) * day
		}
		created, err := h.service.Create(r.Context(), owner, expiresIn)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, createdDocument{keyDocument: documentOf(created.Key), Key: created.Secret, ServiceAccount: created.ServiceAccount})
	})
}

// readCreateRequest reads the create body: empty, or one JSON object. Anything
// else, such as whitespace alone, a value that is not an object or content after
// the object, is refused.
func readCreateRequest(w http.ResponseWriter, r *http.Request) (createRequest, bool) {
	var body createRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCreateBodyBytes))
	if err == nil && len(raw) > 0 {
		if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
			err = errors.New("not an object")
		} else {
			err = json.Unmarshal(trimmed, &body)
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "the request body must be empty or a JSON object with an optional expiresInDays"})
		return createRequest{}, false
	}
	return body, true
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
			writeJSON(w, http.StatusBadRequest, errorDocument{Type: errorInvalidRequest, Message: "the key ID must be a positive integer"})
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
	writeJSON(w, http.StatusInternalServerError, errorDocument{Type: errorInternal, Message: "the caller could not be determined"})
	return Owner{}, false
}

func writeError(w http.ResponseWriter, err error) {
	f := classify(err)
	writeJSON(w, f.status, errorDocument{Type: f.typ, Message: f.message, Reason: f.reason})
}

// HostErrors writes the key routes' fixed documents for host failures: the
// refusal of a caller who is not a user, and an internal failure.
type HostErrors struct{}

var _ host.ErrorWriter = HostErrors{}

// WriteHostError writes the fixed document for a host failure.
func (HostErrors) WriteHostError(w http.ResponseWriter, category host.ErrorCategory) {
	if category == host.ErrorPermission {
		writeJSON(w, http.StatusForbidden, errorDocument{Type: errorForbidden, Message: "coding-agent keys are available to signed-in users only"})
		return
	}
	writeJSON(w, http.StatusInternalServerError, errorDocument{Type: errorInternal, Message: "the request could not be completed"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
