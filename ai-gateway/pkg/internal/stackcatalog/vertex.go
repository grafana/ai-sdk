package stackcatalog

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
)

var errVertexCredential = errors.New("modelcatalog: invalid Vertex service-account credential")

type vertexCredential struct {
	ClientEmail string `json:"clientEmail"`
	PrivateKey  string `json:"privateKey"`
}

func decodeVertexCredential(raw string) (vertexCredential, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return vertexCredential{}, errVertexCredential
	}
	for name, value := range fields {
		switch name {
		case "auth", "token_uri", "tokenUri", "tokenURI", "credentials", "credential_source", "credentialSource",
			"credentialFile", "credentialsFile", "client_email", "private_key", "serviceAccountKey",
			"serviceAccountKeyEnv", "apiKey", "apiKeyEnv", "baseURL", "quotaProject", "quota_project_id":
			if string(value) != "null" && string(value) != `""` {
				return vertexCredential{}, errVertexCredential
			}
		}
	}
	var credential vertexCredential
	if err := json.Unmarshal([]byte(raw), &credential); err != nil || strings.TrimSpace(credential.ClientEmail) == "" || strings.TrimSpace(credential.PrivateKey) == "" {
		return vertexCredential{}, errVertexCredential
	}
	return credential, nil
}

// VertexCredentialRedactions extracts readable fields without validating or using
// the account. A partial decode still protects the fields it could read.
func VertexCredentialRedactions(raw string) (fields []string, complete bool) {
	var credential vertexCredential
	err := json.Unmarshal([]byte(raw), &credential)
	return []string{credential.ClientEmail, credential.PrivateKey}, err == nil &&
		strings.TrimSpace(credential.ClientEmail) != "" && strings.TrimSpace(credential.PrivateKey) != ""
}

// ResolveVertex rebuilds an explicit saved account and returns the credential
// fields to protect in execution failure summaries.
func ResolveVertex(provider config.Provider, raw string) (config.ResolvedVertex, []string, error) {
	credential, err := decodeVertexCredential(raw)
	if err != nil {
		return config.ResolvedVertex{}, nil, err
	}
	account, err := credential.account(provider)
	if err != nil {
		return config.ResolvedVertex{}, nil, err
	}
	return account, []string{credential.ClientEmail, credential.PrivateKey}, nil
}

func (credential vertexCredential) account(provider config.Provider) (config.ResolvedVertex, error) {
	key, err := json.Marshal(struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}{
		Type: "service_account", ClientEmail: credential.ClientEmail,
		PrivateKey: credential.PrivateKey, TokenURI: config.VertexTokenEndpoint,
	})
	if err != nil {
		return config.ResolvedVertex{}, errVertexCredential
	}
	return config.ResolvedVertex{
		Auth: config.VertexServiceAccount, Project: provider.Project, Location: provider.Location, ServiceAccountKey: string(key),
	}, nil
}
