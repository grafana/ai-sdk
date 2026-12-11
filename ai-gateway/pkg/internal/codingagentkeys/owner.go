package codingagentkeys

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/authlib/types"
	"k8s.io/apimachinery/pkg/util/cache"
)

const (
	ownerCacheSize = 1024
	ownerHitTTL    = time.Minute
	ownerMissTTL   = 10 * time.Second
	ownerReads     = 4
)

// OwnerAccount is the verified service-account reference, not an owner claim.
type OwnerAccount struct {
	ID  int64
	UID string
}

// OwnerAccountFromAuth matches the signed actor claims to the authorized stack
// and principal. AuthInfo's subject is typed numeric; its identifier is the UID.
func OwnerAccountFromAuth(info types.AuthInfo, namespace, principal string) OwnerAccount {
	if info == nil || info.GetNamespace() != namespace ||
		info.GetIdentityType() != types.TypeServiceAccount || info.GetUID() != principal {
		return OwnerAccount{}
	}
	ns, err := types.ParseNamespace(namespace)
	if err != nil || ns.StackID < 1 {
		return OwnerAccount{}
	}
	typ, subject, err := types.ParseTypeID(info.GetSubject())
	if err != nil || typ != types.TypeServiceAccount {
		return OwnerAccount{}
	}
	id, err := strconv.ParseInt(subject, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != subject || !validUID(info.GetIdentifier()) {
		return OwnerAccount{}
	}
	return OwnerAccount{ID: id, UID: info.GetIdentifier()}
}

type ownerKey struct {
	stack int64
	OwnerAccount
}

// OwnerLookup caches best-effort Cloud account-name attribution across exports.
type OwnerLookup struct {
	issuer Issuer
	cache  *cache.LRUExpireCache
	reads  chan struct{}
}

// NewOwnerLookup uses the existing stack-scoped Cloud issuer, if configured.
func NewOwnerLookup(issuer Issuer) *OwnerLookup {
	if issuer == nil {
		return nil
	}
	return &OwnerLookup{issuer: issuer, cache: cache.NewLRUExpireCache(ownerCacheSize), reads: make(chan struct{}, ownerReads)}
}

// Resolve returns only the owner UID. The export caller supplies a deadline.
func (l *OwnerLookup) Resolve(ctx context.Context, namespace string, ref OwnerAccount) string {
	if ref.ID < 1 || !validUID(ref.UID) {
		return ""
	}
	ns, err := types.ParseNamespace(namespace)
	if err != nil || ns.StackID < 1 {
		return ""
	}
	key := ownerKey{ns.StackID, ref}
	if owner, ok := l.cache.Get(key); ok {
		return owner.(string)
	}
	select {
	case l.reads <- struct{}{}:
		defer func() { <-l.reads }()
	default:
		return ""
	}
	if ctx.Err() != nil {
		return ""
	}
	owner := l.lookup(ctx, namespace, ns.OrgID, ref)
	if ctx.Err() != nil {
		return ""
	}
	ttl := ownerHitTTL
	if owner == "" {
		ttl = ownerMissTTL
	}
	l.cache.Add(key, owner, ttl)
	return owner
}

func (l *OwnerLookup) lookup(ctx context.Context, namespace string, orgID int64, ref OwnerAccount) string {
	g, err := l.issuer(ctx, namespace)
	if err != nil {
		return ""
	}
	account, err := g.GetAccount(ctx, ref.ID)
	if err != nil || account.ID != ref.ID || account.OrgID != orgID || account.UID != ref.UID {
		return ""
	}
	owner, ok := strings.CutPrefix(account.Name, accountNamePrefix)
	if !ok || !validUID(owner) {
		return ""
	}
	return owner
}

func validUID(uid string) bool {
	const maxUID = 40
	if len(uid) == 0 || len(uid) > maxUID {
		return false
	}
	for i := range len(uid) {
		c := uid[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
