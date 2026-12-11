# Spec Delta

## MODIFIED Requirements

### Requirement: Provider construction and identity

The `providers/openai` Go module SHALL expose `NewResponses(apiKey, modelID string, opts ...Option) provider.LanguageModel` and `NewResponsesWithClient(client openai.Client, modelID string, opts ...Option) provider.LanguageModel`, backed by Responses via `github.com/openai/openai-go/v4`. Both SHALL implement provider.LanguageModel, report v4 and the supplied modelID, accept functional options, and neither panic nor call the network during construction.

#### Scenario: Construct a Responses model
- **WHEN** `NewResponses("test-key", "gpt-4o")` is called
- **THEN** it returns a non-nil `provider.LanguageModel`
- **AND** `Provider()` is `"openai"`, `ModelID()` is `"gpt-4o"`, and `SpecificationVersion()` is `"v4"`

#### Scenario: Base URL override for testing
- **WHEN** `NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithBaseURL(server.URL)))` is constructed with a trusted TLS test server
- **THEN** subsequent `DoGenerate`/`DoStream` calls target the overridden base URL

#### Scenario: Provider integration supplies a configured client
- **WHEN** a provider integration passes a configured official v4 SDK client to `NewResponsesWithClient`
- **THEN** subsequent model calls retain the client's endpoint, authentication, headers, retries, and transport

#### Scenario: Provider integration overrides identity
- **WHEN** a provider integration constructs a model with `WithProviderName("example.responses")`
- **THEN** `Provider()` returns `"example.responses"`
- **AND** generated provider metadata continues to use the stable `"openai"` namespace
- **AND** OpenAI-specific call options continue to resolve from the `"openai"` namespace

#### Scenario: Default constructor retains Azure-only options
- **WHEN** an existing `NewResponses` model receives only `ProviderOptions["azure"]`
- **THEN** generate and stream requests continue to apply those options

#### Scenario: Empty provider identity override
- **WHEN** a model is constructed with `WithProviderName("")`
- **THEN** `Provider()` remains `"openai"`

#### Scenario: Custom provider identity continues a stored response
- **WHEN** a model with a custom provider identity emits an assistant item ID and that content is included in a later prompt
- **THEN** request conversion emits an `item_reference` for the stored item instead of resending the assistant content

#### Scenario: Azure continuation omits top-level options
- **WHEN** a model configured with an Azure identity emits Azure-namespaced assistant metadata and a later continuation includes that metadata without top-level Azure options
- **THEN** request conversion still reads the Azure item ID and emits an `item_reference`

### Requirement: OpenAI client and request-option ownership

The API-key constructor SHALL create a standard OpenAI client with the supplied key and default Provider() "openai". The preconfigured-client constructor SHALL preserve provider-owned client configuration. Both SHALL accept `WithRequestOptions` with `github.com/openai/openai-go/v4/option.RequestOption` for model request options and `WithProviderName` for integrations overriding `Provider()`.

#### Scenario: OpenAI client and request-option ownership

- **WHEN** a configured client is supplied with a custom provider name and model request options
- **THEN** calls SHALL retain configured endpoint/authentication/headers/retries/transport, apply request options and report the overridden identity

## ADDED Requirements

### Requirement: Native OpenAI credential transport

The native OpenAI provider SHALL retain the official SDK's authenticated transport guard and SHALL NOT enable a plaintext or loopback exception on behalf of callers. With default authenticated transport, a plaintext base URL SHALL fail before a request reaches the endpoint. HTTPS SHALL retain normal certificate verification.

#### Scenario: Authenticated plaintext override
- **WHEN** a native API-key model generates or streams with an `http://` base URL and default authenticated transport
- **THEN** the call SHALL fail before any request or credential reaches the destination, including on loopback

#### Scenario: Untrusted certificate
- **WHEN** a native API-key model calls an HTTPS endpoint whose certificate is not trusted by its HTTP client
- **THEN** the call SHALL fail without delivering credentials to the HTTP handler
