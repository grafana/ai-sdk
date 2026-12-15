package gateway

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	sdkconfig "github.com/grafana/grafana-plugin-sdk-go/config"

	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
)

const codingAgentKeysPath = "/coding-agent-keys"

func newCodingAgentIssuer(mode gatewayauth.AccessMode, env config.LookupEnv, logger *slog.Logger) codingagentkeys.Issuer {
	client := codingagentkeys.NewHTTPClient()
	switch mode {
	case gatewayauth.AccessModeSelfHosted:
		if edition, _ := env("GF_EDITION"); edition != "Open Source" {
			root, _ := env(sdkconfig.AppURL)
			token, _ := env(sdkconfig.AppClientSecret)
			return codingagentkeys.ManagedIssuer(root, token, client)
		}
	case gatewayauth.AccessModeCloud:
		root, _ := env(config.SettingName("grafana_com_api_url"))
		token, _ := env(config.SettingName("grafana_com_api_token"))
		issuer, err := codingagentkeys.CloudIssuer(root, token, authn.TokenExchangeConfig{
			TokenExchangeURL: apiAccessEnv(env, pluginauth.EnvVarAPIAccessTokenExchangeURL),
			Token:            apiAccessEnv(env, pluginauth.EnvVarAPIAccessCAPToken),
		}, client)
		if err != nil {
			logger.Warn("cloud coding-agent key issuance unavailable", "reason", err.Error())
		}
		return issuer
	}
	return nil
}

func newCodingAgentKeys(issuer codingagentkeys.Issuer, logger *slog.Logger) http.Handler {
	return codingAgentKeysHandler{keys: codingagentkeys.New(issuer, manifestdata.LocalManifest().ManifestData.Group, PluginID, logger)}
}

func codingAgentKeyRoutes(handler http.Handler) []route {
	const label = "coding_agent_keys"
	return []route{
		{method: http.MethodGet, path: codingAgentKeysPath, label: label, handler: handler, errors: codingAgentKeyErrors{}},
		{method: http.MethodPost, path: codingAgentKeysPath, label: label, handler: handler, errors: codingAgentKeyErrors{}},
		{method: http.MethodDelete, path: codingAgentKeysPath, label: label, handler: handler, errors: codingAgentKeyErrors{}},
	}
}

type codingAgentKeysHandler struct{ keys *codingagentkeys.Service }

func (h codingAgentKeysHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info, _ := types.AuthInfoFrom(ctx)
	caller, ok := gatewayauth.CallerFromContext(ctx)
	if !ok || info == nil || !types.IsIdentityType(info.GetIdentityType(), types.TypeUser) || info.GetIdentifier() == "" {
		writeCodingAgentKeyError(w, codingagentkeys.ErrPermissionDenied)
		return
	}
	uid := info.GetIdentifier()
	var err error
	switch r.Method {
	case http.MethodGet:
		var key *codingagentkeys.Key
		key, err = h.keys.View(ctx, caller.Namespace, uid)
		if err == nil {
			writeCodingAgentKeyJSON(w, http.StatusOK, struct {
				Key *codingagentkeys.Key `json:"key"`
			}{key})
		}
	case http.MethodPost:
		var token string
		token, err = h.keys.Create(ctx, caller.Namespace, uid)
		if err == nil {
			writeCodingAgentKeyJSON(w, http.StatusCreated, struct {
				Token string `json:"token"`
			}{token})
		}
	case http.MethodDelete:
		err = h.keys.Revoke(ctx, caller.Namespace, uid)
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
		}
	}
	if err != nil {
		writeCodingAgentKeyError(w, err)
	}
}

type codingAgentKeyErrors struct{}

func (codingAgentKeyErrors) WriteHostError(w http.ResponseWriter, category host.ErrorCategory) {
	if category == host.ErrorPermission {
		writeCodingAgentKeyError(w, codingagentkeys.ErrPermissionDenied)
		return
	}
	writeCodingAgentKeyError(w, nil)
}

func writeCodingAgentKeyError(w http.ResponseWriter, err error) {
	status, code, message := http.StatusBadGateway, "grafana_error", "Grafana could not manage the coding-agent key"
	switch {
	case errors.Is(err, codingagentkeys.ErrPermissionDenied):
		status, code, message = http.StatusForbidden, "permission_denied", "coding-agent key access denied"
	case errors.Is(err, codingagentkeys.ErrAccountUnusable):
		status, code, message = http.StatusConflict, "account_unusable", "the coding-agent service account cannot be used for this operation"
	case errors.Is(err, codingagentkeys.ErrUnsupported):
		status, code, message = http.StatusNotImplemented, "unsupported", "coding-agent key management is not supported here"
	}
	writeCodingAgentKeyJSON(w, status, struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{code, message})
}

func writeCodingAgentKeyJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
