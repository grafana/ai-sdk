# gateway-provider-configuration Specification

## Purpose
Define how the authenticated Gateway command configures named provider instances that back public models, keeping explicit configuration authoritative and outbound traffic bounded while separating configured/operator identity from supported native response identity.

## Requirements

### Requirement: Configured provider state cannot influence BYOK
Startup provider-instance and candidate-policy configuration, secret resolution, configured endpoints and account-bound models SHALL belong only to configured-account access. BYOK construction SHALL use built-in adapters, native destinations or the account's listed baseURL, and request credentials, without that configuration or ambient SDK credentials. Credential-independent transport infrastructure SHALL stay reusable without shared mutable authentication state.

#### Scenario: Configured provider of the same type exists
- **WHEN** an OpenAI BYOK request arrives and an OpenAI instance has a configured custom endpoint and key
- **THEN** the request SHALL use the native OpenAI destination and its supplied key, never the configured instance

#### Scenario: Ambient credentials are present
- **WHEN** ambient Anthropic/OpenAI keys, base URLs or account headers conflict with a BYOK request
- **THEN** they SHALL NOT affect the destination, authentication or account headers

#### Scenario: Configured request includes BYOK
- **WHEN** a configured-access caller supplies providerOptions.gateway.byok
- **THEN** the host SHALL reject it explicitly before provider I/O rather than replace or ignore the configured credential source

#### Scenario: Configured candidate policy exists
- **WHEN** an Anthropic BYOK request selects a model that a configured candidate also serves with a skills policy
- **THEN** BYOK admission SHALL be decided without that policy, under the BYOK rules of gateway-anthropic-skills

### Requirement: OpenAI Responses provider configuration
The Gateway SHALL support `providers.<name>` instances with `type: openai`, a non-empty `apiKeyEnv`, and an optional `baseURL` (default `https://api.openai.com/v1`). A non-empty `baseURL` SHALL pass credential-free endpoint validation and use HTTPS in all modes. The Gateway SHALL send `store: false` on operator-configured OpenAI and Bedrock Mantle Responses attempts across all inbound adapters.

#### Scenario: Configured Responses request does not enable storage
- **WHEN** a unary or streaming call using operator-configured access reaches an OpenAI or Bedrock Mantle Responses model with `store` omitted or set to `false`, directly or as a fallback
- **THEN** the outgoing provider request SHALL explicitly contain `store: false`
- **AND** reasoning models SHALL request `reasoning.encrypted_content` for stateless continuation
- **AND** Responses conversion SHALL apply its stateless history rules, sending eligible history inline rather than referring to stored items.

#### Scenario: ProviderWire caller explicitly enables storage
- **WHEN** a ProviderWire caller sets `providerOptions.openai.store: true`
- **THEN** configured-account access SHALL reject the request before provider I/O with `400` and `param: "store"`
- **AND** BYOK and saved stack catalog access SHALL keep forwarding the caller's option to OpenAI unchanged.

#### Scenario: Standalone provider calls
- **WHEN** an application calls the OpenAI or Bedrock Mantle provider directly through the SDK rather than through the Gateway
- **THEN** the Gateway's storage policy SHALL NOT apply.

#### Scenario: Inbound adapter is stateless
- **WHEN** a caller uses the OpenAI-compatible `/v1/responses` adapter
- **THEN** the adapter SHALL continue to require explicit `store: false` for every credential source because it supports stateless continuation, not replay by reference
- **AND** Chat Completions SHALL continue to refuse `store: true`
- **AND** Anthropic Messages SHALL continue to expose no `store` field and translate OpenAI Responses calls to `store: false` for every supported credential source, including saved stack catalogs. This is an adapter rule, not an extension of the operator storage policy.

#### Scenario: OpenAI provider without a base URL
- **WHEN** a `type: openai` provider sets `apiKeyEnv` but no `baseURL`
- **THEN** configuration SHALL load
- **AND** its models SHALL send requests to `https://api.openai.com/v1/responses`

#### Scenario: Plaintext native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets an `http://` base URL, including a loopback URL or an entry in `custom_endpoints`
- **THEN** the Gateway SHALL fail startup before readiness or provider I/O
- **AND** the error SHALL identify `providers.<name>.baseURL` and the HTTPS requirement without echoing the URL or credentials

#### Scenario: Custom HTTPS native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets a valid HTTPS base URL not in `custom_endpoints`
- **THEN** startup SHALL accept the endpoint and runtime SHALL use the shared model client to reach it without consulting the list

### Requirement: Strict OpenAI startup configuration failures
Configuration SHALL remain strict YAML, and every failure SHALL occur during startup before readiness. Operator model IDs and aliases SHALL follow the shared public-ID grammar, including `@` and `+` after the first character and the 320-byte bound.

#### Scenario: Strict OpenAI startup configuration failures
- **WHEN** an OpenAI provider YAML contains an unknown key
- **THEN** strict configuration SHALL fail during startup before readiness

### Requirement: OpenAI Responses construction ignores SDK environment defaults
Each public model backed by an `openai` provider SHALL be constructed once through `providers/openai.NewResponsesWithClient` with an OpenAI Responses service assembled only from explicit options: the resolved API key, the configured or default base URL, the Gateway's shared hardened model HTTP client, and zero SDK retries. Canonical IDs and aliases SHALL resolve to the same constructed model.

#### Scenario: SDK environment is poisoned
- **WHEN** `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `OPENAI_ORG_ID`, `OPENAI_PROJECT_ID` and `OPENAI_CUSTOM_HEADERS` hold conflicting values and the provider has no `baseURL`
- **THEN** requests SHALL go to `https://api.openai.com/v1/responses` through the Gateway's model HTTP client with `Authorization: Bearer <resolved key>`
- **AND** requests SHALL NOT carry `OpenAI-Organization`, `OpenAI-Project` or the custom headers

#### Scenario: Unary and streaming calls reach the Responses backend
- **WHEN** an authenticated client invokes an OpenAI public model, unary or streaming
- **THEN** the backend SHALL receive `POST <baseURL>/responses` with the configured backend model ID
- **AND** the ProviderWire streaming finish part SHALL carry the output token total from the backend's completed response

#### Scenario: Responses backend exceeds the byte bound
- **WHEN** an OpenAI Responses backend response exceeds the 16 MiB model transport bound
- **THEN** the call SHALL fail without returning the response
- **AND** the client SHALL receive a fixed safe error

### Requirement: OpenAI SDK environment exclusion and proxy compatibility
The Gateway SHALL NOT construct these models through `openai-go`'s `NewClient`, so ambient SDK configuration, including `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `OPENAI_ORG_ID`, `OPENAI_PROJECT_ID` and `OPENAI_CUSTOM_HEADERS`, SHALL NOT affect Gateway requests. Standard proxy variables such as `HTTPS_PROXY` still apply through the shared transport.

#### Scenario: OpenAI SDK environment exclusion and proxy compatibility
- **WHEN** OPENAI_API_KEY and OPENAI_BASE_URL conflict with configured values while HTTPS_PROXY is set
- **THEN** explicit Gateway configuration SHALL remain authoritative without openai-go NewClient while standard proxy handling SHALL still apply

### Requirement: OpenAI Responses configuration and operator identity boundaries
Authenticated discovery SHALL publish one canonical row per configured model with its name, description and specification provider grafana, plus authorized aliases/primary/fallbacks and provider-instance/provider/providerModelId facts through the gateway-configured-discovery projection. It SHALL NOT contain an OpenAI provider's API key, apiKeyEnv name, baseURL or unrelated configuration. Authorized provider-instance and configured model identifiers SHALL NOT be treated as credentials.

#### Scenario: Discovery lists OpenAI models
- **WHEN** an authorized authenticated client requests the plugin `config` route
- **THEN** the response SHALL list one canonical row per OpenAI model with explicit aliases, primary and ordered fallback facts
- **AND** it SHALL NOT contain provider credentials, secret references, baseURL or unrelated account/provider configuration

#### Scenario: OpenAI returns native identity
- **WHEN** an OpenAI backend reports identity different from its requested/canonical route
- **THEN** registered normal response identity SHALL preserve it while discovery retains authorized configured facts and public errors/operator metadata-only surfaces keep their exclusions

### Requirement: OpenAI runtime errors and operator surface exclusions
Public runtime error responses, access logs and metrics SHALL retain their existing credential/backend-detail exclusions; this feature SHALL NOT expand those surfaces.

#### Scenario: OpenAI runtime errors and operator surface exclusions
- **WHEN** an OpenAI runtime failure includes private backend details
- **THEN** public errors, access logs and metrics SHALL retain existing credential/backend-detail exclusions without expansion

### Requirement: OpenAI normal output identity and typed unary replacement
Those surface-specific restrictions SHALL NOT censor supported normal inference warnings/source ID/display or provider-reported response identity. Registered native id/modelId/timestamp SHALL survive in raw unary and stream output under their runtime contracts; typed unary response replacement SHALL remain explicitly documented. Native response modelId is distinct from configured discovery mappings and canonical operator identity.

#### Scenario: OpenAI normal output identity and typed unary replacement
- **WHEN** a successful OpenAI response reports native id/modelId/timestamp distinct from its configured route
- **THEN** raw unary/stream output SHALL retain registered identity and supported warnings/source display; typed unary replacement SHALL remain documented

### Requirement: OpenAI discovery evidence and tenant protection boundary
Configured secrets and another tenant's state SHALL remain protected. Configured discovery SHALL NOT introduce attempt/failure evidence.

#### Scenario: OpenAI discovery evidence and tenant protection boundary
- **WHEN** an authorized caller discovers configured OpenAI candidates after another request fails
- **THEN** discovery SHALL NOT add attempt/failure evidence or expose configured secrets or another tenant state

### Requirement: OpenAI-compatible provider configuration
Model configuration SHALL accept `providers.<name>` instances with `type: openai-compatible`. Each instance SHALL require a non-empty `apiKeyEnv` and `baseURL` and SHALL accept an optional `providerName`, which SHALL be rejected for `anthropic` providers and, for compatible providers, in the host-owned `gateway` option namespace. An unsupported `type` SHALL fail with `providers.<name>.type` and the list of supported types. Configuration SHALL remain strict YAML, so unknown keys still fail.

#### Scenario: Compatible provider omits the base URL
- **WHEN** a `type: openai-compatible` provider has no `baseURL`
- **THEN** the returned configuration error SHALL name `providers.<name>.baseURL`
- **AND** the process SHALL NOT become ready

#### Scenario: Provider name on an Anthropic provider
- **WHEN** a `type: anthropic` provider sets `providerName`
- **THEN** the returned configuration error SHALL name `providers.<name>.providerName`

#### Scenario: Provider named after the host controls
- **WHEN** a compatible provider sets `providerName` to `gateway`, ` gateway` or `gateway.chat`
- **THEN** the returned configuration error SHALL name `providers.<name>.providerName`

#### Scenario: Provider named grafana
- **WHEN** a compatible provider sets `providerName` to `grafana`
- **THEN** configuration SHALL load and callers SHALL be able to send `grafana` provider options to that backend

#### Scenario: Unsupported provider type
- **WHEN** a provider declares a `type` the command does not support
- **THEN** the returned configuration error SHALL name `providers.<name>.type` and list every supported provider type

#### Scenario: Valid compatible provider resolves
- **WHEN** a compatible provider sets `apiKeyEnv`, `baseURL` and `providerName`, and the referenced environment variable is non-empty
- **THEN** the resolved provider SHALL carry the API key value, base URL and provider name

### Requirement: Compatible structured-output capability setting
Model configuration SHALL accept an optional boolean `supportsStructuredOutputs` on `providers.<name>` instances. It SHALL default to `false`. Setting it to `true` on an `anthropic` or `openai` provider SHALL fail during startup, before readiness, with an error that names `providers.<name>.supportsStructuredOutputs`. Configuration SHALL remain strict YAML. Configured discovery SHALL NOT expose the capability.

#### Scenario: Compatible provider enables structured outputs
- **WHEN** a `type: openai-compatible` provider sets `supportsStructuredOutputs: true` and its other settings are valid
- **THEN** configuration SHALL load
- **AND** the resolved provider SHALL carry the enabled capability with its API key value, base URL and provider name

#### Scenario: Compatible provider omits the setting
- **WHEN** a `type: openai-compatible` provider does not set `supportsStructuredOutputs`
- **THEN** configuration SHALL load and the resolved provider SHALL carry the capability disabled

#### Scenario: Structured outputs enabled on a non-compatible provider
- **WHEN** a `type: anthropic` or `type: openai` provider sets `supportsStructuredOutputs: true`
- **THEN** the returned configuration error SHALL name `providers.<name>.supportsStructuredOutputs` and state that the setting is only supported for openai-compatible providers
- **AND** the process SHALL NOT become ready

#### Scenario: Explicit false on a non-compatible provider
- **WHEN** a `type: anthropic` or `type: openai` provider sets `supportsStructuredOutputs: false`
- **THEN** configuration SHALL load as if the setting were absent

### Requirement: Compatible endpoint validation before readiness
Every failure SHALL occur during startup before readiness, and a non-empty compatible `baseURL` SHALL pass the same credential-free http or https endpoint validation as other provider endpoints.

#### Scenario: Compatible endpoint validation before readiness
- **WHEN** a compatible provider configures a credential-bearing URL or an endpoint with another scheme
- **THEN** startup SHALL reject it before readiness under the shared endpoint validation

### Requirement: Compatible model construction over the bounded model transport
Each public model backed by an `openai-compatible` provider SHALL be constructed once through `providers/openai-compatible` with the resolved API key, the configured `baseURL`, the configured `primary.model` as the backend model ID, the configured `supportsStructuredOutputs` capability, and the Gateway's hardened model HTTP client. The Gateway SHALL NOT retry a failed compatible request. Canonical IDs and aliases SHALL resolve to the same constructed model.

#### Scenario: Unary and streaming calls reach the configured backend
- **WHEN** an authenticated client invokes a compatible public model by canonical ID or alias, unary or streaming
- **THEN** the backend SHALL receive `POST <baseURL>/chat/completions` with `Authorization: Bearer <resolved key>` and the configured backend model ID

#### Scenario: Structured-output capability reaches each compatible candidate
- **WHEN** a compatible provider used as a primary or configured fallback candidate sets `supportsStructuredOutputs: true`
- **THEN** the model constructed for that candidate SHALL send JSON-schema response formats
- **AND** a compatible provider without the setting SHALL be constructed with the capability disabled
- **AND** when a primary and a fallback candidate have opposite settings, each candidate's backend request SHALL use the response format of its own provider's setting

#### Scenario: Backend redirects
- **WHEN** a compatible backend responds with an HTTP redirect
- **THEN** the redirect target SHALL receive no request
- **AND** the client SHALL receive a fixed safe error

#### Scenario: Backend response exceeds the byte bound
- **WHEN** a compatible backend response exceeds the 16 MiB model transport bound
- **THEN** the call SHALL fail without returning the response
- **AND** the client SHALL receive a fixed safe error

### Requirement: Compatible streams request usage
Streaming requests to `openai-compatible` backends SHALL send `stream_options.include_usage: true` so ProviderWire finish parts carry backend token counts. This SHALL be unconditional for Gateway-constructed compatible models. A backend that omits the usage chunk SHALL still finish the stream.

#### Scenario: Backend reports streaming usage
- **WHEN** a compatible backend returns a usage chunk for a streamed request
- **THEN** the ProviderWire finish part SHALL carry the reported output token total

#### Scenario: Stream request carries the usage option
- **WHEN** the Gateway sends a streaming request to a compatible backend
- **THEN** the request body SHALL contain `"stream_options":{"include_usage":true}`

### Requirement: Compatible stream cancellation
When a client cancels an established stream from a compatible public model, the Gateway SHALL cancel the in-flight backend request and SHALL keep serving.

#### Scenario: Client cancels an established stream
- **WHEN** a client cancels a compatible stream after `stream-start`
- **THEN** the backend request SHALL observe connection close
- **AND** the plugin SHALL continue serving requests and report healthy

### Requirement: Compatible configuration and operator identity boundaries
Authenticated discovery SHALL publish one canonical row per configured model with its name, description and specification provider grafana, plus authorized aliases/primary/fallbacks and provider-instance/effective-provider/providerModelId facts through the gateway-configured-discovery projection. The effective provider SHALL reflect the configured providerName or existing constructor default.

#### Scenario: Discovery lists compatible models
- **WHEN** an authorized authenticated client requests the plugin `config` route
- **THEN** the response SHALL list one canonical row per compatible model with explicit aliases, primary and ordered fallback facts
- **AND** it SHALL NOT contain credentials, secret references, baseURL, error bodies or unrelated account/provider configuration

#### Scenario: Backend failure carries a secret
- **WHEN** a compatible backend returns 502 with a secret marker in its error body
- **THEN** the client error, access logs and metrics SHALL retain their existing exclusions for that marker and private provider configuration
- **AND** discovery SHALL NOT reflect the runtime error or turn configured candidates into attempted/selected facts

#### Scenario: Compatible backend returns native identity
- **WHEN** a successful compatible response supplies native response identity
- **THEN** raw unary/stream output SHALL retain its registered fields while canonical routing/operator identity and typed unary replacement stay unchanged

### Requirement: Compatible discovery credential exclusions and authorized identifiers
Configured discovery SHALL NOT contain API keys, apiKeyEnv names, baseURL, backend error bodies or unrelated configuration. Authorized provider-instance/providerName/model identifiers SHALL NOT be categorically concealed. Configured discovery SHALL NOT add native bodies/headers, runtime provider identity or attempt/failure evidence.

#### Scenario: Compatible discovery credential exclusions and authorized identifiers
- **WHEN** provider configuration contains a key-looking providerName beside a secret apiKeyEnv and backend URL
- **THEN** it SHALL retain authorized provider-instance/providerName/model identifiers and exclude credentials, references, URLs, native transport and runtime evidence

### Requirement: Compatible operator exclusions do not censor normal output
Public runtime error responses, access logs and metrics SHALL retain their existing credential/backend-detail exclusions; discovery SHALL NOT enable additional operator capture or runtime diagnostic transport. Supported normal inference warnings/source ID/display and provider-reported response identity SHALL remain caller-visible under their runtime contracts despite those surface-specific configuration/operator restrictions.

#### Scenario: Compatible operator exclusions do not censor normal output
- **WHEN** a compatible request succeeds with native source display after a previous secret-bearing backend failure
- **THEN** operator surfaces SHALL keep their existing exclusions without extra capture or diagnostics, while normal supported warnings/source/identity remain caller-visible

### Requirement: Compatible native model identity and tenant protection
Returned native modelId SHALL NOT be replaced with canonical route identity. Secrets and another tenant's state SHALL remain protected independently of ordinary scalar/display strings.

#### Scenario: Compatible native model identity and tenant protection
- **WHEN** a successful compatible response supplies a native modelId different from the route
- **THEN** output SHALL retain native modelId rather than canonical replacement while secrets and another tenant state remain protected

### Requirement: OpenAI Responses shared bounded transport
OpenAI Responses models SHALL use the shared model HTTP client and inherit its redirect rejection, streaming-only response-header timeout and non-streamed response size limit under gateway-resource-policy. No provider-specific transport setting SHALL exist. Gateway SHALL NOT bypass authenticated HTTPS enforcement or certificate verification, including for loopback.

#### Scenario: OpenAI Responses shared bounded transport
- **WHEN** an OpenAI backend redirects, stalls its response headers during streaming setup, exceeds the byte bound in a unary response, or streams more than 16 MiB
- **THEN** the shared client SHALL enforce the same bounds as for every other provider type, and only the long stream SHALL succeed

#### Scenario: Native OpenAI endpoint has an untrusted certificate
- **WHEN** the shared client connects to a native OpenAI HTTPS endpoint with an untrusted certificate
- **THEN** the TLS connection SHALL fail without delivering the authenticated HTTP request
- **AND** the failure SHALL use existing safe provider error handling without disclosing credentials

### Requirement: Compatible shared bounded transport
The compatible model HTTP client SHALL be the shared model HTTP client used for every provider type, so compatible backends inherit redirect rejection, streaming-only response-header timeout and non-streamed response size limit under gateway-resource-policy. No provider-specific transport setting SHALL be added.

#### Scenario: Compatible shared bounded transport
- **WHEN** a compatible backend redirects, exceeds the byte bound in a unary response, stalls response headers during streaming setup, or streams more than 16 MiB
- **THEN** the shared client SHALL enforce the same bounds without provider-specific settings, and only the long stream SHALL succeed

### Requirement: Stack catalog provider keys
Stack catalogs SHALL use each decrypted secure value, keyed by provider name, only for that catalog's candidates in the request that supplied it. Candidates SHALL use the shared model HTTP client and their type's native endpoint or a listed `baseURL` where supported. Operator providers, keys and endpoints, BYOK accounts and ambient SDK credentials SHALL NOT affect a stack-catalog call, and stack-catalog credentials SHALL NOT affect other calls.

#### Scenario: Stack catalog and operator catalog share a provider name
- **WHEN** the operator catalog's `anthropic` provider has a custom endpoint and key, and a stack catalog's `anthropic` provider has its own key
- **THEN** a stack-catalog call SHALL send the stack catalog's key to the native Anthropic endpoint, and an operator-catalog call SHALL keep using the operator key and endpoint

#### Scenario: Ambient credentials are present
- **WHEN** `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` or `OPENAI_BASE_URL` hold conflicting values
- **THEN** they SHALL NOT change the destination or authentication of a stack-catalog call

#### Scenario: Concurrent catalogs
- **WHEN** two requests for different stack catalogs with different keys for the same provider type run at once
- **THEN** each provider request SHALL carry only its own catalog's key

#### Scenario: Stack catalog with a listed endpoint
- **WHEN** a stack catalog's `openai-compatible` provider sets a listed `baseURL: https://llm.example.com/v1`
- **THEN** its key SHALL be sent only to that endpoint, through the shared model client

#### Scenario: Saved Bedrock provider sends only its stored signing credentials
- **WHEN** a listed saved target is invoked with a complete bundle, with or without a session token, and conflicting ambient AWS region, keys and Bedrock bearer token are available
- **THEN** the outbound Converse request SHALL use only the stored bundle, include a session token only if stored in that bundle, use the configured source region and `bedrock` signing scope, and encode the exact target as one path segment at the native regional Runtime endpoint

### Requirement: Serving without an operator catalog
Without an operator catalog, configured callers SHALL get a discovery document with no models, and every model ID SHALL fail as model not found with zero provider requests. BYOK SHALL behave as with an operator catalog.

#### Scenario: Configured discovery without an operator catalog
- **WHEN** a configured caller requests `config` on a Gateway started without `model_catalog`
- **THEN** the response SHALL be a successful discovery document with an empty `models` list

#### Scenario: Configured call without an operator catalog
- **WHEN** a configured caller requests any model, with or without routing controls
- **THEN** the call SHALL fail with the model not found document, with zero provider requests

#### Scenario: BYOK without an operator catalog
- **WHEN** a BYOK caller sends valid accounts in `cloud` mode on a Gateway started without `model_catalog`
- **THEN** the call SHALL succeed as it would with an operator catalog

### Requirement: Regional operator Bedrock instances

The operator catalog SHALL accept named `type: bedrock` instances with an explicit `region` and listed Converse model IDs or inference profiles. Each instance SHALL use the deployment workload credential chain with SigV4 for the configured region and the regional Bedrock Runtime HTTPS endpoint. It MUST NOT accept `apiKeyEnv`, `baseURL`, or settings belonging to another provider type.

#### Scenario: Named targets retain their signing scopes
- **WHEN** two configured instances use different regions and one has an inference-profile ARN as its target
- **THEN** each attempted request SHALL use its configured regional authority and `bedrock` SigV4 scope with the exact configured model or profile encoded as one path segment
- **AND** conflicting ambient region, bearer and inference endpoint settings SHALL NOT change the account or destination

#### Scenario: Only local checks at startup
- **WHEN** the plugin initializes an operator catalog
- **THEN** a missing or malformed region, incompatible provider setting or invalid destination shape SHALL fail startup without exposing secret values or performing credential retrieval, endpoint probes or inference
- **AND** valid settings SHALL allow readiness without claiming that the credentials or target permit inference

#### Scenario: Existing key-based instances remain strict
- **WHEN** an existing key-based provider is configured without a required API-key reference or a resolved nonempty key
- **THEN** Bedrock's workload credential path SHALL NOT make that provider valid or available

### Requirement: Operator-only Bedrock account access
Bedrock workload credentials SHALL be available only to authorized invocations of listed operator-catalog routes. Discovery SHALL retain its existing authorized route and candidate projection without probing AWS or exposing credential sources or signing material. Request BYOK SHALL use only its own accounts under gateway-request-byok. Unlisted operator Bedrock selectors SHALL NOT be enabled. Saved catalog routes SHALL NOT access operator credentials.

#### Scenario: Authenticated aliases discover and invoke configured Bedrock
- **WHEN** an authorized caller discovers then invokes a listed route by public ID or alias
- **THEN** discovery SHALL report configured candidate identity and order, while execution SHALL report only the established actual attempt evidence and preserve the supported native identity of the answer
- **AND** an unauthorized caller SHALL NOT discover or invoke the route

#### Scenario: Credential or selector cannot cross boundaries
- **WHEN** a caller uses request BYOK on a configured path, attempts to invoke an unlisted operator Bedrock target, or a saved Bedrock catalog has a missing or invalid decrypted bundle
- **THEN** that selection SHALL fail before it can retrieve workload credentials or make a Bedrock call

#### Scenario: Saved credentials do not grant request-only access
- **WHEN** a request-only caller lacks an eligible Bedrock BYOK account and a saved Bedrock instance exists
- **THEN** the saved credential SHALL NOT make a BYOK selection valid

#### Scenario: Saved catalog credentials cannot affect the operator catalog
- **WHEN** a saved Bedrock instance shares a name with an operator Bedrock instance
- **THEN** an authorized listed operator invocation SHALL still use only the workload credential chain specified for that operator instance, never the saved bundle

#### Scenario: Bedrock BYOK is separate from operator settings
- **WHEN** an authorized Cloud BYOK caller requests the same native model as a configured operator route
- **THEN** the Gateway SHALL use only the request's eligible accounts and SHALL NOT retrieve workload credentials or consult the configured route

### Requirement: Bedrock follows configured fallback and safe evidence

Bedrock SHALL participate in the existing ordered, bounded attempt rules as primary and fallback, with no narrowing of already-mapped requests to text. It SHALL preserve cancellation and MUST NOT replay after output or effects commit an attempt. Credential and signing material SHALL NOT appear in Gateway failure evidence, response headers or operator capture. Capture policy SHALL NOT change ordinary caller output.

#### Scenario: Mixed-provider route and commitment
- **WHEN** an eligible configured attempt fails before commitment
- **THEN** the next configured or authorized request-ordered candidate SHALL receive the supported mapped history, content and tools in its own representation
- **AND** when an attempt instead emits output or effects before failing, no later attempt SHALL begin

#### Scenario: Safe native failure evidence
- **WHEN** an ordinary unary or streaming native failure has supported diagnostics
- **THEN** it SHALL retain useful message, type, code, status and retryability in the existing summary positions, subject to existing bounds and redaction of actual credential and signing values
- **AND** a chain, signing or authentication failure SHALL NOT expose secret-bearing source details or introduce new request ID summary fields
- **AND** incomplete HTTP error bodies SHALL NOT supply native failure diagnostics, and stream diagnostic redaction SHALL NOT alter ordinary raw events
- **AND** enabling or disabling optional operator capture SHALL NOT change the caller's result or routing

### Requirement: Bedrock plugin host evidence

Automated tests SHALL use the real configured plugin path, dummy credentials and deterministic native responses to verify Bedrock over all three existing inference routes. Both the registered TypeScript Gateway client and the independent Go Grafana client SHALL exercise ProviderWire V4 unary and streaming calls. Synthetic Gateway evidence SHALL NOT be represented as imported provider conformance or a live recording.

#### Scenario: ProviderWire reasoning continuation through the plugin
- **WHEN** the first Bedrock response carries signed reasoning and the caller replays the returned reasoning in a second ProviderWire request
- **THEN** the native second request SHALL carry the original signed text and opaque signature as Bedrock reasoning content
- **AND** usage, warnings, finish information and supported native response identity and metadata SHALL use the established ProviderWire representation

#### Scenario: Unsupported custom tool result through the plugin
- **WHEN** the real Bedrock adapter receives valid ProviderWire history with a custom tool-result part it does not support on a Bedrock-only route
- **THEN** it SHALL refuse the part before native I/O and the Gateway SHALL return its fixed safe HTTP 400 without echoing caller content

### Requirement: Explicit operator Vertex account configuration

The startup operator catalog SHALL accept named `type: vertex` providers
with explicit `project`, `location` and `auth`. `service-account` SHALL
require `serviceAccountKeyEnv` to resolve to a valid Google service-account
key. `deployment-identity` SHALL forbid that reference and resolve only
operator-managed ADC. Missing or invalid key material SHALL NOT select ADC.

#### Scenario: Invalid shape or credential fails before readiness

- **WHEN** auth is omitted or unknown, both credential sources are specified, a required key reference or value is missing, or the service-account key is malformed or selects a noncanonical token destination
- **THEN** startup SHALL reject the configuration with a credential-safe error and SHALL NOT send an inference request
- **AND** shape errors SHALL be detected before secret lookup; Vertex SHALL NOT accept inline keys or other provider types' API-key, endpoint or capability overrides

#### Scenario: Existing API-key rules remain fail closed

- **WHEN** a provider has an unrecognized type, or an `anthropic`, `openai` or `openai-compatible` provider lacks its required `apiKeyEnv` reference or resolved key
- **THEN** startup SHALL reject it before provider I/O; the Vertex auth modes SHALL NOT apply to those types

#### Scenario: An explicit key coexists with deployment credentials

- **WHEN** a valid service-account key is configured and deployment ADC is also available
- **THEN** the selected Vertex candidate SHALL use only the configured key and SHALL NOT resolve ADC, including after a key-flow failure

#### Scenario: Other account sources cannot borrow operator credentials

- **WHEN** a caller has Cloud request BYOK or saved catalog account access
- **THEN** that access SHALL NOT expose or borrow the operator's Vertex instance, credential or deployment identity

### Requirement: Vertex native destinations and bounded account transport

The Gateway SHALL use built-in Google HTTPS model endpoints over its
bounded transport with zero SDK retries. Explicit-key token exchange SHALL
use only `https://oauth2.googleapis.com/token` with bounded HTTP I/O
independent of any one attempt. Every attempt SHALL have a bounded token
wait. Credentials SHALL remain scoped to the configured account.

#### Scenario: Publisher belongs to the model target

- **WHEN** an operator primary or fallback references a Vertex instance
- **THEN** the target SHALL require the exact publisher `anthropic` and a bare native `model` ID; the connection SHALL NOT accept a publisher
- **AND** missing, empty, null, or unsupported publishers SHALL fail startup before credential lookup; non-Vertex targets SHALL omit the field
- **AND** duplicate destinations and candidate construction SHALL distinguish publisher from the instance and model, without changing the `vertex` routing slug

#### Scenario: The configured target is validated

- **WHEN** startup validates a Vertex destination
- **THEN** project and model SHALL be safe path segments and location a single DNS label
- **AND** syntactically valid model IDs SHALL NOT require membership of a curated list

#### Scenario: Both auth modes reach the native boundary

- **WHEN** an authenticated caller invokes a configured Vertex candidate in unary or streaming mode
- **THEN** the Google bearer token SHALL come from that instance's selected credential source
- **AND** the request SHALL target the configured project and location and the SDK-resolved Claude ID with `:rawPredict` or `:streamRawPredict` respectively
- **AND** the request SHALL carry the Vertex Anthropic version in the body, with no model field, direct Anthropic key or version header, or default beta query

#### Scenario: An attempt is canceled while a token is refreshing

- **WHEN** an attempt is canceled while waiting on a cold or expired token
- **THEN** its wait SHALL remain bounded and the canceled attempt SHALL NOT start model I/O
- **AND** a canceled caller SHALL NOT poison the refresh for another caller

#### Scenario: Provider-owned credential retrieval outlasts the wait deadline

- **WHEN** the deployment credential source has not returned at the token-wait deadline
- **THEN** the caller SHALL stop waiting without inference on that candidate
- **AND** the SDK SHALL retain the single in-flight refresh slot for that constructed model until the source returns, without spawning a replacement

#### Scenario: Credential retrieval fails before inference

- **WHEN** a configured Vertex unary call or stream setup fails during credential retrieval
- **THEN** the candidate SHALL pass only a safe auth failure or context outcome into routing and attempt observation, without retaining the underlying credential error, body or cause
- **AND** existing retry and attribution rules SHALL still apply; native inference responses and caller-owned request metadata SHALL NOT be rewritten

### Requirement: Vertex candidates stay in configured discovery and execution

Vertex primary and fallback candidates SHALL use the existing configured
authorization, route selection, attempt, diagnostic and observation
contracts. Discovery SHALL use the existing published fields with the
configured provider-instance name, provider slug `vertex`, publisher and bare
configured model ID. Attempt evidence SHALL report publisher separately from
provider and model ID. Neither projection SHALL add account settings or credentials.

#### Scenario: A public alias uses Vertex in a mixed-provider route

- **WHEN** an authorized caller discovers and invokes the alias
- **THEN** discovery SHALL describe the canonical ID, alias and configured candidates without invoking inference
- **AND** the existing fallback rules SHALL govern each actual attempt, including no replay after commitment or provider effects
- **AND** the returned native model identity SHALL be preserved independently of the alias, configured candidates and canonical observation identity

### Requirement: Optional operator provider serving settings

Operator `model_catalog` providers SHALL accept optional `serveAllModels` and `modelBlocklist` as supported by their provider type. An omitted or false switch means listed models only. An omitted or empty blocklist blocks no IDs; providers that support blocklists SHALL accept one while the switch is off. Startup credential and endpoint checks SHALL still apply.

#### Scenario: Existing catalog
- **WHEN** an existing valid operator catalog omits both fields
- **THEN** it SHALL remain valid and its providers SHALL serve listed models only

#### Scenario: Empty model map
- **WHEN** an operator catalog declares `models: {}` and a valid provider opts in
- **THEN** startup SHALL accept the empty map
- **AND** startup SHALL refuse an empty map without an opted-in provider, or a missing or null map

#### Scenario: Vertex remains listed-only
- **WHEN** an operator Vertex provider sets `serveAllModels: true`
- **THEN** startup SHALL refuse the opt-in with a field-path error
- **AND** exact blocklists SHALL still be checked against listed Vertex targets

#### Scenario: Bedrock remains listed-only
- **WHEN** an operator Bedrock provider specifies `serveAllModels` or `modelBlocklist`, including false or an empty blocklist
- **THEN** startup SHALL refuse those settings before resolving credentials
- **AND** a configured Bedrock instance SHALL NOT participate in unlisted selection or provider inventory

#### Scenario: Instance name cannot qualify a selector
- **WHEN** a provider opts in with a name that contains a slash or does not meet blocklist ID validation
- **THEN** startup SHALL refuse the opt-in

### Requirement: Validate operator provider blocklists

Each operator `modelBlocklist` SHALL use the shared ID grammar and entry count. It SHALL compare exact backend IDs on the same instance, including the configured bare spelling of listed Vertex targets, and SHALL apply to Anthropic `serverFallbacks`. Configuration loading SHALL reject invalid fields and conflicts before resolving secrets, regardless of the switch. Errors SHALL identify fields without echoing blocklist entries or credentials.

#### Scenario: Wrong field type or invalid entries
- **WHEN** either setting has the wrong type, or a blocklist exceeds 128 entries, contains an exact duplicate, or contains an invalid ID
- **THEN** startup SHALL fail; blocklist IDs SHALL meet the shared public-ID grammar and 320-byte bound

#### Scenario: Conflicting primary, Gateway fallback or explicit Anthropic fallback
- **WHEN** a backend ID is both blocked and used as a listed primary or Gateway fallback, or allowed by either candidate's Anthropic `serverFallbacks.models` on the same provider instance
- **THEN** startup SHALL fail even if `serveAllModels` is off
- **AND** an otherwise valid target with that ID on another provider instance SHALL NOT conflict

#### Scenario: Vendor chooses the fallback
- **WHEN** an Anthropic candidate enables `allowDefault` on a provider with a nonempty blocklist
- **THEN** startup SHALL fail because the Gateway cannot check which model Anthropic will choose

### Requirement: Listed operator Claude targets on Microsoft Foundry

The operator catalog SHALL accept named `type: azure-foundry` instances with an explicit HTTPS `baseURL` and `apiKeyEnv`. The endpoint SHALL be a Foundry resource host or its `/anthropic` root. Every primary or fallback target on the instance SHALL specify a bare canonical Claude `model` ID and a separate bare `deployment` name. Foundry instances SHALL NOT support Entra deployment identity, provider inventory, unlisted selectors, or the `skills` and `serverFallbacks` policies.

#### Scenario: Validate before readiness

- **WHEN** the Gateway loads a catalog with a missing or invalid endpoint, a missing or invalid credential reference or value, an invalid target, or an unsupported provider or target setting
- **THEN** startup SHALL fail with a safe error and without inference or an endpoint probe
- **AND** configuration shape errors SHALL fail before secret lookup

#### Scenario: Discover listed routes without using the key

- **WHEN** an authorized operator-catalog caller requests discovery
- **THEN** discovery SHALL report public IDs, aliases, configured candidate order, instance names, routing slug `azure`, and canonical Claude IDs without calling Foundry or publishing endpoints, credentials, or deployment names

#### Scenario: Credentials remain operator-only

- **WHEN** a caller uses request BYOK or selects a saved stack catalog
- **THEN** they SHALL NOT use the operator's Foundry instance, deployments, or credentials

### Requirement: Foundry follows configured execution and native Anthropic mapping

Foundry candidates SHALL use the shared Anthropic adapter and bounded model transport and SHALL participate in the existing configured execution path with ordered fallback and commitment. The routing slug SHALL be `azure`. Routing SHALL deduplicate Foundry destinations by instance and deployment name; distinct deployments of the same model SHALL remain independently selectable.

#### Scenario: Invoke the same catalog from each inference route

- **WHEN** an authorized operator-catalog caller selects a Foundry route by public ID or alias using ProviderWire V4, Anthropic Messages, or OpenAI Chat Completions in unary or streaming mode
- **THEN** the selected native request SHALL send the configured API key and the deployment name as its model
- **AND** normalized native identity in ProviderWire V4 and Chat Completions SHALL use the canonical Claude model ID, with provider `azure` where carried
- **AND** Anthropic Messages SHALL continue to report the canonical public catalog ID; no normalized identity SHALL use the deployment name

#### Scenario: Preserve native fallback metadata without attributing a Foundry hop

- **WHEN** Foundry returns an Anthropic fallback marker on a ProviderWire V4 call
- **THEN** the native custom content and optional raw stream events SHALL be preserved, but Gateway attribution SHALL NOT derive a served model ID from the marker
- **AND** the existing Messages and Chat Completions response subsets SHALL NOT be expanded

#### Scenario: Use Foundry as an alternative to another provider

- **WHEN** a configured non-Foundry primary fails before commitment and the Foundry candidate is next in the ordering
- **THEN** the Foundry candidate SHALL be attempted under the existing fallback rules
- **AND** output or provider effects that commit the primary SHALL prevent the later attempt

### Requirement: Regional operator Bedrock Mantle instances

The operator model catalog SHALL accept named `type: bedrock-mantle` instances with only an explicit AWS `region`. Listed targets SHALL be bare vendor-qualified Mantle model IDs. The Gateway SHALL use the AWS workload credential chain and sign requests for the configured region with the `bedrock-mantle` service at the SDK-resolved regional Mantle HTTPS Responses endpoint.

#### Scenario: Startup is local and strict

- **WHEN** a Mantle catalog is loaded
- **THEN** startup SHALL NOT retrieve AWS credentials or invoke AWS
- **AND** a missing or invalid region, an unsupported field even if empty, or an invalid target SHALL fail startup without exposing secrets

#### Scenario: Conflicting ambient settings

- **WHEN** an authorized request selects an instance with a different region from ambient AWS settings, or an ambient Bedrock bearer token or base URL is present
- **THEN** the request SHALL use the configured region and SDK-resolved regional destination, sign with scope `<region>/bedrock-mantle/aws4_request`, and never use bearer authentication

### Requirement: Bedrock Mantle is limited to listed operator routes

Mantle SHALL be available only to authorized invocations of listed operator-catalog candidates. Discovery SHALL report configured candidate identities and aliases with routing slug `bedrock-mantle`, without contacting AWS or exposing credentials or endpoint configuration.

#### Scenario: A selector or credential source crosses boundaries

- **WHEN** a caller selects an unlisted Mantle target, sends request BYOK for Mantle or configures Mantle in a saved catalog
- **THEN** it SHALL NOT retrieve or use operator workload credentials

### Requirement: Mantle executes through the existing Responses translations

Mantle SHALL participate as a primary or fallback under existing Gateway ordering and commitment rules. Its actual attempt attribution SHALL be `bedrock-mantle.responses`. The Gateway SHALL use the bounded model transport and support unary and streaming calls through ProviderWire V4 and the existing OpenAI Chat Completions subset. The Anthropic Messages subset SHALL treat Mantle as an OpenAI Responses candidate under its existing approximation rules.

#### Scenario: A mixed route falls back to Mantle

- **WHEN** a non-Mantle primary returns a retryable failure before commitment and a listed Mantle fallback succeeds
- **THEN** the Gateway SHALL report the selected Mantle attempt without changing the public route ID

#### Scenario: Mantle reflects request signing material in diagnostics

- **WHEN** an upstream error or response identifier contains signing values from the current attempt
- **THEN** normalized and raw error evidence and the returned response identifiers SHALL NOT expose the signing values
- **AND** recognized AWS authentication failures SHALL use a fixed safe diagnostic

#### Scenario: Routing controls target Mantle

- **WHEN** a caller uses `bedrock-mantle` in `gateway.order` or `gateway.only`
- **THEN** the controls SHALL match the Mantle provider slug rather than its instance name or attempt attribution
