## Purpose

Define construction and request-target requirements for direct and Vertex Anthropic providers, and keep explicit direct configuration authoritative over ambient SDK environment defaults.

## Requirements

### Requirement: Direct Anthropic construction ignores SDK environment defaults

`providers/anthropic.New` SHALL disable SDK environment defaults at client construction, supply the explicit key as `X-Api-Key`, and default `anthropic-version` to `2023-06-01`. Ambient SDK configuration SHALL be ignored; the explicit key and provider request options SHALL remain authoritative. Vertex SHALL retain its separate Google-auth construction.

#### Scenario: Ambient SDK configuration is not loaded
- **WHEN** a direct model is constructed with ambient `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_PROFILE`, fallback profiles, federation variables, identity-token files/tokens, or `ANTHROPIC_CUSTOM_HEADERS`
- **THEN** the SDK SHALL ignore those sources during construction and requests
- **AND** the explicit `apiKey` argument and provider request options SHALL remain authoritative

#### Scenario: Environment base URL is poisoned
- **WHEN** `ANTHROPIC_BASE_URL` points to a poison server and the direct model has an explicit request-option base URL
- **THEN** unary and streaming requests SHALL use only the explicit base URL
- **AND** the poison server SHALL receive no request

#### Scenario: Environment credentials and profiles are poisoned
- **WHEN** ambient API key, auth token, explicit/fallback profile, federation, organization, and identity-token environment sources contain conflicting or invalid values
- **THEN** direct model construction and requests SHALL use only the `apiKey` argument
- **AND** no profile or federation configuration SHALL be loaded or surfaced

#### Scenario: Environment custom headers are poisoned
- **WHEN** `ANTHROPIC_CUSTOM_HEADERS` defines a marker or credential-bearing header
- **THEN** the direct provider SHALL not send that header
- **AND** explicit reviewed request options SHALL continue to work

### Requirement: Direct Anthropic requests use the upstream Messages target

Direct unary and streaming models SHALL use `/v1/messages` without implicit `beta=true`, preserving beta headers and body conversion. The SDK beta query SHALL be removed before explicit caller options, retaining other query parameters, repeated-value order and raw SDK overrides. Snapshots SHALL compare the full target against registered TypeScript expectations without filtering beta or rewriting expectations.

#### Scenario: Default unary and streaming targets
- **WHEN** a direct Anthropic model sends a unary or streaming request without explicit query options
- **THEN** the target is `/v1/messages` without a query
- **AND** existing authentic conformance requests match the registered TypeScript expectations

#### Scenario: Beta features remain header-driven
- **WHEN** a direct model requests beta features through provider options
- **THEN** their `anthropic-beta` headers remain present on unary and streaming requests
- **AND** no implicit `beta=true` query is added

#### Scenario: Explicit caller query options
- **WHEN** a caller supplies unrelated query options with ordered repeated values
- **THEN** those parameters and repeated-value order remain present
- **AND** the implicit SDK beta query is absent

#### Scenario: Deliberate caller beta override
- **WHEN** a caller explicitly sets the beta query using the existing raw SDK request options
- **THEN** that explicit value is retained rather than removed by the provider's default

### Requirement: Vertex Anthropic requests use the upstream Vertex targets

Vertex Anthropic SHALL send unary requests to `:rawPredict` and streaming requests to `:streamRawPredict` with no implicit query, matching the TypeScript Vertex adapter at the pinned upstream revision. The provider SHALL remove any implicit `beta=true` before applying explicit caller request options. Existing Vertex routing, authentication, beta feature headers, and body conversion SHALL remain intact.

#### Scenario: Default Vertex unary and streaming targets
- **WHEN** a Vertex Anthropic model sends a unary or streaming request without explicit query options
- **THEN** the target uses the Vertex project, location, and resolved model route, ends in the corresponding operation, and has no query
- **AND** the request uses Google bearer authentication, preserves `anthropic-beta` features as headers, and sends `anthropic_version` in the body instead of a `model` field

#### Scenario: Explicit Vertex caller query options
- **WHEN** a caller supplies raw SDK request options with unrelated query parameters or an explicit `beta` query
- **THEN** unary and streaming requests retain those values, including repeated-value order, without an extra implicit `beta=true`

Credential-free transport tests compare the complete request target without filtering. They do not establish live Vertex acceptance.

### Requirement: Explicit Vertex keys never select deployment identity

`NewVertex` SHALL use Google Application Default Credentials (ADC). `NewVertexWithCredentials` SHALL use only the supplied service account key and SHALL NOT fall back to ADC or apply the ambient Google quota project. Both constructors SHALL require a location consisting of one DNS label.

#### Scenario: Valid explicit key at setup
- **WHEN** an explicit model is constructed with a Vertex project and location and a `service_account` JSON document containing a nonblank `client_email` and a valid PKCS #1 or PKCS #8 RSA private key of at least 1024 bits
- **THEN** construction SHALL validate the configuration locally without exchanging a token or calling Vertex
- **AND** the first call SHALL obtain a token for the supplied account using the trusted `token_uri` (a nonempty absolute HTTPS URL string without user info or a fragment), or the Google default when that field is absent
- **AND** the key document's `project_id` and `private_key_id` SHALL NOT be required, and routing SHALL use the constructor's Vertex project

#### Scenario: Invalid explicit key at setup
- **WHEN** the explicit key is missing, malformed, of another credential type, or fails required field, key, or endpoint validation
- **THEN** construction SHALL return an error without echoing the key document or endpoint value, attempting ADC discovery, or contacting the token or inference endpoint

### Requirement: Custom Vertex clients retain authorization

Vertex constructors SHALL layer Google authorization onto a supplied HTTP client without replacing its underlying transport.

#### Scenario: Client supplied at construction
- **WHEN** `WithHTTPClient` supplies an HTTP client to either Vertex constructor
- **THEN** inference SHALL use that client's transport with Google bearer authorization layered onto it, without mutating the caller's client
- **AND** key-based token exchange SHALL also use the supplied client, retaining its timeout and redirect policy; metadata-server authentication retains its separate transport

#### Scenario: Key-based token exchange is canceled
- **WHEN** the constructor context is canceled or reaches its deadline while a key-based token exchange is in progress for either constructor
- **THEN** the token request and response body read SHALL observe cancellation
- **AND** an individual inference call's context SHALL NOT govern token exchange shared by model calls

#### Scenario: Canceling a call that is waiting for a token
- **WHEN** calls to an explicit-key model or an ADC model with `WithHTTPClient` share an in-progress token exchange
- **THEN** each call, including the one that started the exchange, SHALL be able to stop waiting on its own cancellation without sending inference or interrupting any live waiter
- **AND** the model SHALL use at most one in-progress token source call and SHALL NOT share cached tokens with another constructed model
- **AND** the exchange deadline or constructor cancellation SHALL stop waiters and cancel token HTTP requests through the configured token transport
- **AND** a provider-owned lookup that ignores that cancellation SHALL continue to occupy the model's exchange slot until it returns

ADC without `WithHTTPClient` retains the SDK's default Google transport and synchronous token lookup.

#### Scenario: Managed token-source failure before inference
- **WHEN** the token source fails or the exchange deadline expires while the call and model contexts are live
- **THEN** the startup error SHALL match `ErrVertexTokenSource` and retain the original cause for a trusted caller
- **AND** constructor errors, canceled call or model contexts, and errors from inference SHALL NOT carry the marker

#### Scenario: ADC with a deployment quota project
- **WHEN** `NewVertex` is constructed with `GOOGLE_CLOUD_QUOTA_PROJECT` set
- **THEN** inference SHALL use that quota project with the default or supplied client
- **AND** the provider SHALL NOT add the deployment quota project to token requests or explicit-key inference
