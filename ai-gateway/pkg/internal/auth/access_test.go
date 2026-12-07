package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestAccessPolicy_Decide(t *testing.T) {
	cloudHost := newHost(t, platformhost.TopologyCloud)
	selfHost := newHost(t, platformhost.TopologySelfHosted)
	cloud := chains{t: t, host: cloudHost}
	self := chains{t: t, host: selfHost}
	allowlisted := AccessPolicy{Mode: AccessModeCloud, InternalServices: []string{"svc-a"}}
	emptyAllowlist := AccessPolicy{Mode: AccessModeCloud}
	selfHosted := AccessPolicy{Mode: AccessModeSelfHosted}
	selfHostedAllowlisted := AccessPolicy{Mode: AccessModeSelfHosted, InternalServices: []string{"svc-a"}}

	tests := []struct {
		name       string
		policy     AccessPolicy
		keys       *platformhost.Host
		token      string
		namespace  string
		access     AccountAccess
		identity   string
		attributed string
	}{
		{name: "cloud allowlisted direct service", policy: allowlisted, token: cloud.cloud(cloud.service("svc-a", testNamespace)), access: ConfiguredAccounts, attributed: "svc-a"},
		{name: "cloud allowlisted service for a user", policy: allowlisted, token: cloud.cloud(cloud.exchange("svc-a", cloud.identity(types.TypeUser, "u1"))), access: ConfiguredAccounts, identity: "user:u1", attributed: "svc-a"},
		{name: "cloud wildcard internal token", policy: allowlisted, token: cloud.cloud(cloud.service("svc-a", "*")), access: ConfiguredAccounts, attributed: "svc-a"},
		{name: "cloud relay without a user", policy: allowlisted, token: cloud.cloud(cloud.exchange("relay", cloud.service("svc-a", testNamespace))), access: Refused},
		{name: "cloud relay of a user call", policy: allowlisted, token: cloud.cloud(cloud.exchange("relay", cloud.exchange("svc-a", cloud.identity(types.TypeUser, "u1")))), access: RequestBYOK, identity: "user:u1"},
		{name: "cloud front-door user", policy: allowlisted, token: cloud.frontDoor(types.TypeUser, "u1"), access: RequestBYOK, identity: "user:u1"},
		{name: "cloud front-door service account", policy: allowlisted, token: cloud.frontDoor(types.TypeServiceAccount, "sa1"), access: RequestBYOK, identity: "service-account:sa1"},
		{name: "cloud front-door anonymous", policy: allowlisted, token: cloud.frontDoor(types.TypeAnonymous, "anon"), access: Refused},
		{name: "cloud service off the allowlist", policy: allowlisted, token: cloud.cloud(cloud.service("svc-b", testNamespace)), access: Refused},
		{name: "cloud case near-match", policy: allowlisted, token: cloud.cloud(cloud.service("SVC-A", testNamespace)), access: Refused},
		{name: "cloud whitespace near-match", policy: allowlisted, token: cloud.cloud(cloud.service("svc-a ", testNamespace)), access: Refused},
		{name: "cloud empty allowlist service", policy: emptyAllowlist, token: cloud.cloud(cloud.service("svc-a", testNamespace)), access: Refused},
		{name: "cloud empty allowlist user", policy: emptyAllowlist, token: cloud.frontDoor(types.TypeUser, "u1"), access: RequestBYOK, identity: "user:u1"},
		{name: "self-hosted service account", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeServiceAccount, "sa1")), access: ConfiguredAccounts, identity: "service-account:sa1"},
		{name: "self-hosted user", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeUser, "u1")), access: ConfiguredAccounts, identity: "user:u1"},
		{name: "self-hosted service with a user", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.exchange("svc-a", self.identity(types.TypeUser, "u1"))), access: ConfiguredAccounts, identity: "user:u1"},
		{name: "self-hosted anonymous", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeAnonymous, "anon")), access: Refused},
		{name: "self-hosted service without a user", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("svc-a", testNamespace)), access: Refused},
		{name: "self-hosted allowlisted direct service", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("svc-a", testNamespace)), access: ConfiguredAccounts, attributed: "svc-a"},
		{name: "self-hosted allowlisted service for a user", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.exchange("svc-a", self.identity(types.TypeUser, "u1"))), access: ConfiguredAccounts, identity: "user:u1", attributed: "svc-a"},
		{name: "self-hosted service off the allowlist", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("svc-b", testNamespace)), access: Refused},
		{name: "self-hosted user off the allowlist", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.exchange("svc-b", self.identity(types.TypeUser, "u1"))), access: ConfiguredAccounts, identity: "user:u1"},
		{name: "self-hosted relay without a user", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.exchange("relay", self.service("svc-a", testNamespace))), access: Refused},
		{name: "self-hosted case near-match", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("SVC-A", testNamespace)), access: Refused},
		{name: "self-hosted allowlisted service for another namespace", policy: selfHostedAllowlisted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("svc-a", testNamespace)), namespace: otherNamespace, access: Refused},
		{name: "missing route namespace", policy: allowlisted, token: cloud.cloud(cloud.service("svc-a", testNamespace)), namespace: "-", access: Refused},
		{name: "cloud allowlisted service for another namespace", policy: allowlisted, token: cloud.cloud(cloud.service("svc-a", testNamespace)), namespace: otherNamespace, access: Refused},
		{name: "cloud front-door user for another namespace", policy: allowlisted, token: cloud.frontDoor(types.TypeUser, "u1"), namespace: otherNamespace, access: Refused},
		{name: "self-hosted user for another namespace", policy: selfHosted, keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeUser, "u1")), namespace: otherNamespace, access: Refused},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			keys := cloudHost
			if tc.keys != nil {
				keys = tc.keys
			}
			authenticator, err := NewPlatformAuthenticator(PlatformConfig{PluginID: testPluginID, Group: testGroup, Keys: keys.Keys()})
			require.NoError(t, err)
			info, err := authenticator.Authenticate(context.Background(), platformTokens{access: tc.token})
			require.NoError(t, err)
			namespace := tc.namespace
			switch tc.namespace {
			case "":
				namespace = testNamespace
			case "-":
				namespace = ""
			}
			caller := tc.policy.Decide(info, namespace)
			if tc.access == Refused {
				assert.Equal(t, Caller{access: Refused}, caller)
				return
			}
			assert.Equal(t, tc.access, caller.AccountAccess())
			assert.Equal(t, namespace, caller.Namespace)
			assert.Equal(t, tc.identity, caller.Identity)
			assert.Equal(t, tc.attributed, caller.AttributedService())
			assert.Equal(t, expectedCallerType(tc.identity, tc.attributed), caller.Type())
		})
	}
}

// expectedCallerType is the caller type a table case implies: an attributed
// internal service, else its identity actor's type.
func expectedCallerType(identity, attributed string) extension.CallerType {
	switch {
	case attributed != "":
		return extension.CallerInternalService
	case strings.HasPrefix(identity, "service-account:"):
		return extension.CallerServiceAccount
	default:
		return extension.CallerUser
	}
}

func TestAccessPolicy_DecideCatalog(t *testing.T) {
	cloudHost := newHost(t, platformhost.TopologyCloud)
	selfHost := newHost(t, platformhost.TopologySelfHosted)
	cloud := chains{t: t, host: cloudHost}
	self := chains{t: t, host: selfHost}
	policies := map[string]AccessPolicy{
		"cloud":       {Mode: AccessModeCloud, InternalServices: []string{"svc-a"}},
		"self-hosted": {Mode: AccessModeSelfHosted},
	}
	tests := []struct {
		name       string
		keys       *platformhost.Host
		token      string
		namespace  string
		refused    bool
		identity   string
		attributed string
	}{
		{name: "cloud user", token: cloud.frontDoor(types.TypeUser, "u1"), identity: "user:u1", attributed: platformhost.FrontDoorService},
		{name: "cloud service account", token: cloud.frontDoor(types.TypeServiceAccount, "sa1"), identity: "service-account:sa1", attributed: platformhost.FrontDoorService},
		{name: "access policy alone", token: cloud.cloud(cloud.service("svc-b", testNamespace)), attributed: "svc-b"},
		{name: "allowlisted access policy alone", token: cloud.cloud(cloud.service("svc-a", testNamespace)), attributed: "svc-a"},
		{name: "access policy acting for a user", token: cloud.cloud(cloud.exchange("svc-b", cloud.identity(types.TypeUser, "u1"))), identity: "user:u1", attributed: "svc-b"},
		{name: "wildcard access policy", token: cloud.cloud(cloud.service("svc-b", "*")), attributed: "svc-b"},
		{name: "cloud anonymous", token: cloud.frontDoor(types.TypeAnonymous, "anon"), refused: true},
		{name: "self-hosted user", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeUser, "u1")), identity: "user:u1"},
		{name: "self-hosted service acting alone", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.service("svc-a", testNamespace)), attributed: "svc-a"},
		{name: "relay of an anonymous viewer", token: cloud.cloud(cloud.exchange("relay", cloud.exchange(platformhost.FrontDoorService, cloud.identity(types.TypeAnonymous, "anon")))), refused: true},
		{name: "self-hosted anonymous", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeAnonymous, "anon")), refused: true},
		{name: "access policy for another namespace", token: cloud.cloud(cloud.service("svc-b", testNamespace)), namespace: otherNamespace, refused: true},
		{name: "user for another namespace", token: cloud.frontDoor(types.TypeUser, "u1"), namespace: otherNamespace, refused: true},
		{name: "missing route namespace", token: cloud.frontDoor(types.TypeUser, "u1"), namespace: "-", refused: true},
	}
	for mode, policy := range policies {
		for _, tc := range tests {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				keys := cloudHost
				if tc.keys != nil {
					keys = tc.keys
				}
				authenticator, err := NewPlatformAuthenticator(PlatformConfig{PluginID: testPluginID, Group: testGroup, Keys: keys.Keys()})
				require.NoError(t, err)
				info, err := authenticator.Authenticate(context.Background(), platformTokens{access: tc.token})
				require.NoError(t, err)
				namespace := tc.namespace
				switch tc.namespace {
				case "":
					namespace = testNamespace
				case "-":
					namespace = ""
				}
				caller := policy.DecideCatalog(info, namespace)
				if tc.refused {
					assert.Equal(t, Caller{access: Refused}, caller)
					return
				}
				assert.Equal(t, Caller{Namespace: namespace, Identity: tc.identity, callerType: expectedCatalogCallerType(tc.identity), access: CatalogAccounts, attributedService: tc.attributed}, caller)
			})
		}
	}
	t.Run("nil identity", func(t *testing.T) {
		assert.Equal(t, Caller{access: Refused}, policies["cloud"].DecideCatalog(nil, testNamespace))
	})
}

// expectedCatalogCallerType is the caller type a catalog table case implies:
// its identity actor's type, else an internal service acting alone.
func expectedCatalogCallerType(identity string) extension.CallerType {
	if identity == "" {
		return extension.CallerInternalService
	}
	return expectedCallerType(identity, "")
}

func TestAccessPolicy_DecideUser(t *testing.T) {
	cloudHost := newHost(t, platformhost.TopologyCloud)
	selfHost := newHost(t, platformhost.TopologySelfHosted)
	cloud := chains{t: t, host: cloudHost}
	self := chains{t: t, host: selfHost}
	policies := map[string]AccessPolicy{
		"cloud":       {Mode: AccessModeCloud, InternalServices: []string{"svc-a"}},
		"self-hosted": {Mode: AccessModeSelfHosted, InternalServices: []string{"svc-a"}},
	}
	tests := []struct {
		name      string
		keys      *platformhost.Host
		token     string
		namespace string
		identity  string
	}{
		{name: "cloud user", token: cloud.frontDoor(types.TypeUser, "u1"), identity: "user:u1"},
		{name: "cloud user through a service off the allowlist", token: cloud.cloud(cloud.exchange("svc-b", cloud.identity(types.TypeUser, "u1"))), identity: "user:u1"},
		{name: "self-hosted user", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeUser, "u1")), identity: "user:u1"},
		{name: "cloud service account", token: cloud.frontDoor(types.TypeServiceAccount, "sa1")},
		{name: "self-hosted service account", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeServiceAccount, "sa1"))},
		{name: "cloud anonymous", token: cloud.frontDoor(types.TypeAnonymous, "anon")},
		{name: "self-hosted anonymous", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.identity(types.TypeAnonymous, "anon"))},
		{name: "access policy alone", token: cloud.cloud(cloud.service("svc-b", testNamespace))},
		{name: "allowlisted access policy alone", token: cloud.cloud(cloud.service("svc-a", testNamespace))},
		{name: "wildcard access policy", token: cloud.cloud(cloud.service("svc-b", "*"))},
		{name: "allowlisted service acting for a user", token: cloud.cloud(cloud.exchange("svc-a", cloud.identity(types.TypeUser, "u1")))},
		{name: "self-hosted allowlisted service acting for a user", keys: selfHost, token: self.exchange(platformhost.GrafanaService, self.exchange("svc-a", self.identity(types.TypeUser, "u1")))},
		{name: "user for another namespace", token: cloud.frontDoor(types.TypeUser, "u1"), namespace: otherNamespace},
		{name: "missing route namespace", token: cloud.frontDoor(types.TypeUser, "u1"), namespace: "-"},
	}
	for mode, policy := range policies {
		for _, tc := range tests {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				keys := cloudHost
				if tc.keys != nil {
					keys = tc.keys
				}
				authenticator, err := NewPlatformAuthenticator(PlatformConfig{PluginID: testPluginID, Group: testGroup, Keys: keys.Keys()})
				require.NoError(t, err)
				info, err := authenticator.Authenticate(context.Background(), platformTokens{access: tc.token})
				require.NoError(t, err)
				namespace := tc.namespace
				switch tc.namespace {
				case "":
					namespace = testNamespace
				case "-":
					namespace = ""
				}
				caller := policy.DecideUser(info, namespace)
				if tc.identity == "" || tc.namespace != "" {
					assert.Equal(t, Caller{access: Refused}, caller)
					return
				}
				assert.Equal(t, Caller{Namespace: namespace, Identity: tc.identity, callerType: extension.CallerUser, access: KeyManagement}, caller)
			})
		}
	}
	t.Run("nil identity", func(t *testing.T) {
		assert.Equal(t, Caller{access: Refused}, policies["cloud"].DecideUser(nil, testNamespace))
	})
}

func TestAccessMiddleware(t *testing.T) {
	policy := AccessPolicy{Mode: AccessModeCloud, InternalServices: []string{"svc-a"}}
	extra := func(service, identity string) types.AuthInfo {
		var claims authn.Claims[authn.AccessTokenClaims]
		claims.Rest.Namespace = testNamespace
		if identity != "" {
			typ, uid, err := types.ParseTypeID(identity)
			require.NoError(t, err)
			claims.Rest.Actor = &authn.ActorClaims{IDTokenClaims: authn.IDTokenClaims{Type: typ, Identifier: uid}}
		}
		return platformAuthInfo{AuthInfo: authn.NewAccessTokenAuthInfo(claims), directCaller: service}
	}
	tests := []struct {
		name   string
		info   types.AuthInfo
		route  bool
		access AccountAccess
	}{
		{name: "configured", info: extra("svc-a", ""), route: true, access: ConfiguredAccounts},
		{name: "byok", info: extra("front-door", "user:u1"), route: true, access: RequestBYOK},
		{name: "refused", info: extra("svc-b", ""), route: true, access: Refused},
		{name: "no identity", route: true, access: Refused},
		{name: "no route info", info: extra("svc-a", ""), access: Refused},
		{name: "spoofed headers are ignored", info: extra("front-door", ""), route: true, access: Refused},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var served, refused int
			var observed []AccountAccess
			handler := AccessMiddleware(policy.Decide, func(w http.ResponseWriter) {
				refused++
				w.WriteHeader(http.StatusForbidden)
			}, func(_ context.Context, caller Caller) {
				observed = append(observed, caller.AccountAccess())
			}, http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
				served++
				caller, ok := CallerFromContext(request.Context())
				require.True(t, ok)
				assert.Equal(t, testNamespace, caller.Namespace)
			}))
			request := httptest.NewRequest(http.MethodPost, "/", nil)
			request.Header.Set("X-Scope-OrgID", "stacks-2")
			request.Header.Set("X-Grafana-Id", "spoofed")
			ctx := request.Context()
			if tc.info != nil {
				ctx = types.WithAuthInfo(ctx, tc.info)
			}
			if tc.route {
				ctx = resource.WithRouteRequestInfo(ctx, &resource.RouteRequestInfo{FullIdentifier: resource.FullIdentifier{Namespace: testNamespace}})
			}
			handler.ServeHTTP(httptest.NewRecorder(), request.WithContext(ctx))
			assert.Equal(t, []AccountAccess{tc.access}, observed)
			assert.Equal(t, tc.access == Refused, refused == 1)
			assert.Equal(t, tc.access != Refused, served == 1)
		})
	}
}
