package auth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
)

// AccessMode selects how verified callers map to account access.
type AccessMode string

const (
	// AccessModeCloud grants the catalog to allowlisted internal services and
	// request-scoped BYOK to other users and service accounts.
	AccessModeCloud AccessMode = "cloud"
	// AccessModeSelfHosted grants the catalog to allowlisted internal services
	// and to users and service accounts.
	AccessModeSelfHosted AccessMode = "self-hosted"
)

// AccountAccess is the closed outcome of the access check: the account
// population a request may use, or refusal.
type AccountAccess string

const (
	// ConfiguredAccounts allows configured accounts and the catalog.
	ConfiguredAccounts AccountAccess = "configured"
	// RequestBYOK allows only request-supplied provider credentials.
	RequestBYOK AccountAccess = "byok"
	// CatalogAccounts allows only the stack catalog a catalog route serves,
	// with that catalog's provider keys.
	CatalogAccounts AccountAccess = "catalog"
	// KeyManagement allows only the coding-agent key routes, which use no
	// provider account.
	KeyManagement AccountAccess = "key-management"
	// Refused allows no account access.
	Refused AccountAccess = "refused"
)

// AccessPolicy maps verified callers to account access.
type AccessPolicy struct {
	Mode             AccessMode
	InternalServices []string
}

// ParseAccessPolicy validates the access mode and the comma-separated
// internal service allowlist, which both modes accept.
func ParseAccessPolicy(mode, internalServices string) (AccessPolicy, error) {
	policy := AccessPolicy{Mode: AccessMode(mode)}
	switch policy.Mode {
	case AccessModeCloud, AccessModeSelfHosted:
	case "":
		return AccessPolicy{}, errors.New("config: access mode is required and must be cloud or self-hosted")
	default:
		return AccessPolicy{}, errors.New("config: access mode must be cloud or self-hosted")
	}
	if internalServices == "" {
		return policy, nil
	}
	for entry := range strings.SplitSeq(internalServices, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return AccessPolicy{}, errors.New("config: internal service entries must not be empty")
		}
		if slices.Contains(policy.InternalServices, entry) {
			return AccessPolicy{}, errors.New("config: internal service entries must be unique")
		}
		policy.InternalServices = append(policy.InternalServices, entry)
	}
	return policy, nil
}

// Caller is the private verified caller retained in the request context.
type Caller struct {
	// Namespace is the route namespace the platform authorized.
	Namespace string
	// Identity is the identity actor's typed UID, when present. Extensions,
	// logs and Agent Observability metadata receive it; metric labels and
	// provider requests never do.
	Identity          string
	access            AccountAccess
	attributedService string
	callerType        extension.CallerType
}

// AccountAccess returns the account population the caller may use.
func (caller Caller) AccountAccess() AccountAccess { return caller.access }

// AttributedService returns the service identity that observations may
// attribute, which is set for allowlisted internal services and for catalog
// access.
func (caller Caller) AttributedService() string { return caller.attributedService }

// Type returns the kind of caller: an allowlisted internal service, or the
// identity actor's type. A refused caller has none.
func (caller Caller) Type() extension.CallerType { return caller.callerType }

// Decide maps the verified caller and route namespace to account access. The
// token namespace must cover the route namespace. A refused caller carries no
// other values.
func (policy AccessPolicy) Decide(info types.AuthInfo, namespace string) Caller {
	refused := Caller{access: Refused}
	if info == nil || namespace == "" || !types.NamespaceMatches(info.GetNamespace(), namespace) {
		return refused
	}
	service := single(info.GetExtra()[DirectCallerServiceKey])
	caller := Caller{Namespace: namespace, Identity: identityActor(info), callerType: identityActorType(info)}
	switch {
	case service != "" && slices.Contains(policy.InternalServices, service):
		caller.access, caller.attributedService, caller.callerType = ConfiguredAccounts, service, extension.CallerInternalService
	case caller.Identity == "":
		return refused
	case policy.Mode == AccessModeCloud:
		caller.access = RequestBYOK
	case policy.Mode == AccessModeSelfHosted:
		caller.access = ConfiguredAccounts
	default:
		return refused
	}
	return caller
}

// DecideCatalog maps the verified caller and route namespace to account
// access on a catalog route, where the platform's declared access checks
// decide who may invoke. The token namespace must cover the route namespace,
// and the caller must be a user or service account, or a service acting alone
// whose actor chain holds only services. The access mode does not apply. The
// direct caller's service identity is attributed when present. The caller type
// is the identity actor's, or an internal service for a service acting alone.
func (policy AccessPolicy) DecideCatalog(info types.AuthInfo, namespace string) Caller {
	refused := Caller{access: Refused}
	if info == nil || namespace == "" || !types.NamespaceMatches(info.GetNamespace(), namespace) {
		return refused
	}
	service := single(info.GetExtra()[DirectCallerServiceKey])
	caller := Caller{Namespace: namespace, Identity: identityActor(info), callerType: identityActorType(info), access: CatalogAccounts, attributedService: service}
	if caller.Identity == "" {
		if service == "" || len(info.GetExtra()[ServiceChainKey]) == 0 {
			return refused
		}
		caller.callerType = extension.CallerInternalService
	}
	return caller
}

// DecideUser maps the verified caller and route namespace to key-management
// access on a coding-agent key route, where the platform's declared access
// check has already required the invoke permission. The token namespace must
// cover the route namespace, and the identity actor must be a user: a service
// account, an anonymous viewer and a service acting alone are refused, and so
// is a call relayed by an internal service on the allowlist. The access mode
// does not apply.
func (policy AccessPolicy) DecideUser(info types.AuthInfo, namespace string) Caller {
	refused := Caller{access: Refused}
	if info == nil || namespace == "" || !types.NamespaceMatches(info.GetNamespace(), namespace) {
		return refused
	}
	if !types.IsIdentityType(info.GetIdentityType(), types.TypeUser) || info.GetIdentifier() == "" {
		return refused
	}
	if slices.Contains(policy.InternalServices, single(info.GetExtra()[DirectCallerServiceKey])) {
		return refused
	}
	return Caller{Namespace: namespace, Identity: info.GetUID(), callerType: extension.CallerUser, access: KeyManagement}
}

// identityActor returns the typed UID of the innermost actor when it is a
// user or service account.
func identityActor(info types.AuthInfo) string {
	if !types.IsIdentityType(info.GetIdentityType(), types.TypeUser, types.TypeServiceAccount) || info.GetIdentifier() == "" {
		return ""
	}
	return info.GetUID()
}

// identityActorType returns the caller type of the identity actor when it is a
// user or service account.
func identityActorType(info types.AuthInfo) extension.CallerType {
	if identityActor(info) == "" {
		return ""
	}
	if types.IsIdentityType(info.GetIdentityType(), types.TypeServiceAccount) {
		return extension.CallerServiceAccount
	}
	return extension.CallerUser
}

func single(values []string) string {
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

type callerContextKey struct{}

// Decider maps a verified caller and route namespace to account access, such
// as [AccessPolicy.Decide], [AccessPolicy.DecideCatalog] or
// [AccessPolicy.DecideUser].
type Decider func(info types.AuthInfo, namespace string) Caller

// AccessMiddleware derives the caller's account access from the verified
// identity and route namespace with decide before invoking next. Refused
// requests are answered by refuse and never reach next.
func AccessMiddleware(decide Decider, refuse func(http.ResponseWriter), observe func(context.Context, Caller), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		info, _ := types.AuthInfoFrom(request.Context())
		var namespace string
		if route := resource.RouteRequestInfoFrom(request.Context()); route != nil {
			namespace = route.Namespace
		}
		caller := decide(info, namespace)
		observe(request.Context(), caller)
		if caller.AccountAccess() == Refused {
			refuse(w)
			return
		}
		next.ServeHTTP(w, request.WithContext(context.WithValue(request.Context(), callerContextKey{}, caller)))
	})
}

// CallerFromContext returns the verified caller.
func CallerFromContext(ctx context.Context) (Caller, bool) {
	caller, ok := ctx.Value(callerContextKey{}).(Caller)
	return caller, ok
}
