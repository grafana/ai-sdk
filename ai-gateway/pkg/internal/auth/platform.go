package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/go-jose/go-jose/v4"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
)

const (
	// DirectCallerServiceKey is the AuthInfo extra holding the signed service
	// identity of the first actor, the service that called the plugin host.
	DirectCallerServiceKey = "aigateway.directCallerService"
	// ServiceChainKey is the AuthInfo extra that is present when the verified
	// actor chain holds only services: its innermost actor is not a signed-in
	// identity, such as a user, a service account or an anonymous viewer.
	ServiceChainKey = "aigateway.serviceChain"
)

// ErrNoSigningKeys reports that neither signing key source is configured.
var ErrNoSigningKeys = errors.New("gateway auth: no platform signing keys configured")

// legacySigningKeyEnvVars maps each signing key variable to the name Grafana
// used before it, which is read when the variable is unset.
var legacySigningKeyEnvVars = map[string]string{
	pluginauth.EnvVarGrafanaJWKSURL: "GRAFANA_JWKS_URL",
	pluginauth.EnvVarGrafanaJWKS:    "GRAFANA_JWKS",
}

// SigningKeys returns the platform signing keys from exactly one of
// GF_JWKS_URL or GF_JWKS, following the plugin host's rules. Each falls back
// to its legacy name, GRAFANA_JWKS_URL or GRAFANA_JWKS, when unset.
func SigningKeys(lookupEnv func(string) (string, bool)) (authn.KeyRetriever, error) {
	keysURL := signingKeyEnv(lookupEnv, pluginauth.EnvVarGrafanaJWKSURL)
	keysJSON := signingKeyEnv(lookupEnv, pluginauth.EnvVarGrafanaJWKS)
	switch {
	case keysURL == "" && keysJSON == "":
		return nil, ErrNoSigningKeys
	case keysURL != "" && keysJSON != "":
		return nil, fmt.Errorf("gateway auth: set only one of %s and %s", pluginauth.EnvVarGrafanaJWKSURL, pluginauth.EnvVarGrafanaJWKS)
	case keysURL != "":
		parsed, err := url.Parse(keysURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("gateway auth: %s must be an absolute http or https URL", pluginauth.EnvVarGrafanaJWKSURL)
		}
		return authn.NewKeyRetriever(authn.KeyRetrieverConfig{SigningKeysURL: keysURL}), nil
	default:
		return parseSigningKeys(keysJSON)
	}
}

func signingKeyEnv(lookupEnv func(string) (string, bool), name string) string {
	if value, _ := lookupEnv(name); value != "" {
		return value
	}
	value, _ := lookupEnv(legacySigningKeyEnvVars[name])
	return value
}

type staticKeys map[string]*jose.JSONWebKey

func (keys staticKeys) Get(_ context.Context, keyID string) (*jose.JSONWebKey, error) {
	if key, ok := keys[keyID]; ok {
		return key, nil
	}
	return nil, authn.ErrInvalidSigningKey
}

func parseSigningKeys(raw string) (staticKeys, error) {
	var set jose.JSONWebKeySet
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return nil, fmt.Errorf("gateway auth: %s is not a JSON Web Key Set", pluginauth.EnvVarGrafanaJWKS)
	}
	if len(set.Keys) == 0 {
		return nil, fmt.Errorf("gateway auth: %s has no keys", pluginauth.EnvVarGrafanaJWKS)
	}
	keys := make(staticKeys, len(set.Keys))
	for i := range set.Keys {
		key := &set.Keys[i]
		switch {
		case key.KeyID == "":
			return nil, fmt.Errorf("gateway auth: %s key %d has no key ID", pluginauth.EnvVarGrafanaJWKS, i)
		case !key.IsPublic():
			return nil, fmt.Errorf("gateway auth: %s key %d is not a public key", pluginauth.EnvVarGrafanaJWKS, i)
		case !key.Valid():
			return nil, fmt.Errorf("gateway auth: %s key %d is invalid", pluginauth.EnvVarGrafanaJWKS, i)
		case key.Use != "" && key.Use != "sig":
			return nil, fmt.Errorf("gateway auth: %s key %d is not a signing key", pluginauth.EnvVarGrafanaJWKS, i)
		}
		if _, duplicate := keys[key.KeyID]; duplicate {
			return nil, fmt.Errorf("gateway auth: %s has duplicate key IDs", pluginauth.EnvVarGrafanaJWKS)
		}
		keys[key.KeyID] = key
	}
	return keys, nil
}

// PlatformConfig configures verification of delegated access tokens.
type PlatformConfig struct {
	// PluginID and Group are the accepted token audiences.
	PluginID string
	Group    string
	// Keys verifies token signatures.
	Keys authn.KeyRetriever
}

// NewPlatformAuthenticator returns the plugin authenticator for delegated
// access tokens. Its AuthInfo extras add the direct caller's service
// identity from the verified actor chain.
func NewPlatformAuthenticator(config PlatformConfig) (authn.Authenticator, error) {
	if config.PluginID == "" || config.Group == "" {
		return nil, errors.New("gateway auth: plugin ID and API group audiences are required")
	}
	if config.Keys == nil {
		return nil, errors.New("gateway auth: signing keys are required")
	}
	verifierConfig := authn.VerifierConfig{AllowedAudiences: []string{config.PluginID, config.Group}}
	return platformAuthenticator{verifier: authn.NewAccessTokenVerifier(verifierConfig, config.Keys)}, nil
}

type platformAuthenticator struct {
	verifier *authn.AccessTokenVerifier
}

func (a platformAuthenticator) Authenticate(ctx context.Context, provider authn.TokenProvider) (types.AuthInfo, error) {
	token, ok := provider.AccessToken(ctx)
	if !ok {
		return nil, authn.ErrMissingRequiredToken
	}
	claims, err := a.verifier.Verify(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("gateway auth: verifying access token: %w", err)
	}
	info := platformAuthInfo{AuthInfo: authn.NewAccessTokenAuthInfo(*claims), serviceChain: true}
	if actor := claims.Rest.Actor; actor != nil {
		info.directCaller = actor.ServiceIdentity
		for actor.Actor != nil {
			actor = actor.Actor
		}
		info.serviceChain = actor.Type == ""
	}
	return info, nil
}

type platformAuthInfo struct {
	types.AuthInfo
	directCaller string
	serviceChain bool
}

func (info platformAuthInfo) GetExtra() map[string][]string {
	result := info.AuthInfo.GetExtra()
	if info.directCaller != "" {
		result[DirectCallerServiceKey] = []string{info.directCaller}
	}
	if info.serviceChain {
		result[ServiceChainKey] = []string{"true"}
	}
	return result
}
