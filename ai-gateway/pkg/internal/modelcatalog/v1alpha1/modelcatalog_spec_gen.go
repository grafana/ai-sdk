// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1alpha1

// +k8s:openapi-gen=true
type Provider struct {
	Type                      string   `json:"type"`
	Publisher                 *string  `json:"publisher,omitempty"`
	Project                   *string  `json:"project,omitempty"`
	Location                  *string  `json:"location,omitempty"`
	Auth                      *string  `json:"auth,omitempty"`
	ApiKeyEnv                 *string  `json:"apiKeyEnv,omitempty"`
	ServiceAccountKeyEnv      *string  `json:"serviceAccountKeyEnv,omitempty"`
	TokenURI                  *string  `json:"tokenURI,omitempty"`
	TokenUri                  *string  `json:"token_uri,omitempty"`
	CredentialFile            *string  `json:"credentialFile,omitempty"`
	QuotaProject              *string  `json:"quotaProject,omitempty"`
	BaseURL                   *string  `json:"baseURL,omitempty"`
	ProviderName              *string  `json:"providerName,omitempty"`
	SupportsStructuredOutputs *bool    `json:"supportsStructuredOutputs,omitempty"`
	ServeAllModels            *bool    `json:"serveAllModels,omitempty"`
	ModelBlocklist            []string `json:"modelBlocklist,omitempty"`
}

// NewProvider creates a new Provider object.
func NewProvider() *Provider {
	return &Provider{}
}

// OpenAPIModelName returns the OpenAPI model name for Provider.
func (Provider) OpenAPIModelName() string {
	return "com.github.grafana.ai-sdk.ai-gateway.pkg.internal.modelcatalog.v1alpha1.Provider"
}

// +k8s:openapi-gen=true
type Model struct {
	Name        string   `json:"name"`
	Description *string  `json:"description,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Primary     Target   `json:"primary"`
	Fallback    []Target `json:"fallback,omitempty"`
}

// NewModel creates a new Model object.
func NewModel() *Model {
	return &Model{
		Primary: *NewTarget(),
	}
}

// OpenAPIModelName returns the OpenAPI model name for Model.
func (Model) OpenAPIModelName() string {
	return "com.github.grafana.ai-sdk.ai-gateway.pkg.internal.modelcatalog.v1alpha1.Model"
}

// +k8s:openapi-gen=true
type Target struct {
	Provider  string  `json:"provider"`
	Publisher *string `json:"publisher,omitempty"`
	Model     string  `json:"model"`
}

// NewTarget creates a new Target object.
func NewTarget() *Target {
	return &Target{}
}

// OpenAPIModelName returns the OpenAPI model name for Target.
func (Target) OpenAPIModelName() string {
	return "com.github.grafana.ai-sdk.ai-gateway.pkg.internal.modelcatalog.v1alpha1.Target"
}

// +k8s:openapi-gen=true
type Spec struct {
	Providers map[string]Provider `json:"providers"`
	Models    map[string]Model    `json:"models"`
}

// NewSpec creates a new Spec object.
func NewSpec() *Spec {
	return &Spec{
		Providers: map[string]Provider{},
		Models:    map[string]Model{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for Spec.
func (Spec) OpenAPIModelName() string {
	return "com.github.grafana.ai-sdk.ai-gateway.pkg.internal.modelcatalog.v1alpha1.Spec"
}
