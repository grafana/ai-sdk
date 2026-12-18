# gateway-request-byok Specification

## Purpose

Define catalog-independent native account selection, operator-listed custom endpoints, request isolation and bounded fallback for the internal Gateway BYOK engine, separately from authenticated service admission and deployment activation.

## Requirements

### Requirement: Authenticated request-only destination
Authenticated BYOK SHALL use the shared engine's native model selection without configured lookup or extra byte ceilings. Native model suffixes and provider-owned availability SHALL remain unchanged.

#### Scenario: Authenticated destination policy
- **WHEN** a platform-verified user or service-account caller with BYOK access in `cloud` mode requests native BYOK inference
- **THEN** BYOK inference SHALL require a selector in the existing `ai-language-model-id` header: `provider/model` for direct providers or `vertex/anthropic/model` for Vertex.
- **AND** The selector SHALL be valid UTF-8, have a supported case-sensitive provider prefix before the first slash and a nonempty native-model suffix.
- **AND** The service SHALL reuse the request-only decoder and the existing whole-request and HTTP header bounds without a separate byte ceiling.
- **AND** The native model suffix after any required publisher segment SHALL be preserved, including additional slashes, as model data rather than a URL.
- **AND** Supported providers SHALL be `anthropic`, `openai`, `vertex` and `bedrock`, using direct Anthropic Messages, OpenAI Responses, Claude on Vertex and Bedrock Converse respectively.
- **AND** The selector SHALL NOT resolve configured models, aliases, provider instances, endpoints, defaults or fallback routes.
- **AND** Advisory native model lists SHALL NOT act as a configured-catalog allowlist.
- **AND** Unknown native models SHALL be decided by the selected native provider without unsolicited inventory or validation calls.

#### Scenario: Native model absent from configured catalog
- **WHEN** a valid anthropic/model-name selector and Anthropic request credentials are supplied
- **THEN** the adapter SHALL receive model-name without consulting any catalog, regardless of whether it is configured internally

#### Scenario: Flat configured alias is supplied
- **WHEN** a BYOK caller names assistant or another selector without a provider/model split
- **THEN** selection SHALL fail before I/O rather than expand a configured alias

#### Scenario: Selector boundaries
- **WHEN** a selector has an empty provider/model component, invalid UTF-8 or an unsupported provider
- **THEN** the request SHALL fail with a bounded capability/field diagnostic before provider construction

### Requirement: Request-only native consumption guards
Request-only invocation SHALL retain shared consumption-backed guards before attempts. For direct Anthropic, valid bounded MCP/history, bounded container skills, bounded container IDs, inert markers, unrelated namespaces and Anthropic server-side fallback SHALL survive; invalid consumed state and out-of-bounds skills or container IDs SHALL fail without catalog inventories. Vertex SHALL follow its own native capabilities.

#### Scenario: Request-only consumption policy
- **WHEN** native options and history reach the BYOK model
- **THEN** BYOK invocation SHALL retain gateway-native-provider-options protections at the actual consuming namespace and scope without restoring catalog inventories.
- **AND** Invalid consumed Anthropic MCP configuration/history SHALL fail before native I/O in both invocation modes.
- **AND** For direct Anthropic, container skills and container IDs SHALL follow gateway-anthropic-skills: BYOK SHALL apply only its static request bounds, and configured candidates SHALL also apply their own skills policy and refuse every caller container ID.
- **AND** Direct Anthropic BYOK SHALL forward Anthropic server-side fallback without a policy; configured direct Anthropic invocation SHALL admit it only under gateway-anthropic-server-fallbacks candidate policy, which SHALL NOT apply to BYOK.
- **AND** For direct Anthropic, valid bounded MCP configuration, bounded container skills and configured provider-executed history SHALL remain supported.
- **AND** Harmless ignored fields and unrelated namespaces SHALL NOT be rejected by blanket spelling rules.

#### Scenario: Consumed execution bypass is refused
- **WHEN** an Anthropic BYOK request supplies invalid consumed MCP configuration/history, or container skills or a container ID outside the gateway-anthropic-skills static bounds
- **THEN** it SHALL return the fixed invalid-request error without any credential attempt

#### Scenario: Ordinary native fields survive
- **WHEN** direct Anthropic BYOK options carry a bounded container ID or BYOK options have ignored protected-looking fields in non-consuming scopes
- **THEN** the request SHALL reach the adapter without changing its selected model, account or destination

#### Scenario: Configured container ID is refused
- **WHEN** a configured-account Anthropic candidate receives a non-empty container ID, with or without container skills
- **THEN** that candidate SHALL fail with the fixed invalid-request error before its native request, under gateway-anthropic-skills

#### Scenario: Valid MCP configuration and history survive
- **WHEN** an Anthropic BYOK request supplies valid bounded MCP servers and corresponding provider-executed history
- **THEN** the native adapter SHALL receive the MCP configuration and history without consulting configured accounts

#### Scenario: Bounded container skills survive
- **WHEN** an Anthropic BYOK request supplies bounded `anthropic` or `custom` container skills, with or without a bounded container ID
- **THEN** the native adapter SHALL receive them without consulting configured skills policies or accounts

### Requirement: BYOK capture policy is independent of returned data
Host authorization, explicit credential sources and request isolation SHALL remain intact. Operator capture SHALL be independent of returned values. Gateway-produced summaries SHALL apply gateway-attempt-failure-evidence's configured provider/exporter key policy while retaining BYOK-only echoes and catalog-independent eligibility. BYOK attempts SHALL be captured request-locally in order and published under gateway-attempt-failure-evidence's request-account attribution.

#### Scenario: BYOK privacy and attribution policy
- **WHEN** the host processes request-only credentials and observes execution
- **THEN** Host controls SHALL be consumed for account selection rather than forwarded wholesale to native inference.
- **AND** Logging SHALL use configured field-aware redaction; other exporters SHALL own their capture policies, and metric labels SHALL NOT contain credential payloads.
- **AND** The host SHALL NOT inventory request credentials. Only Gateway-produced native summary fields SHALL apply the configured provider/exporter key policy. Outside the Bedrock-native diagnostic protection, source errors, opaque metadata, ordinary content and unrelated BYOK echoes SHALL remain unchanged. Platform-delegated access tokens and other inbound platform credentials SHALL remain excluded.
- **AND** The host SHALL NOT synthesize diagnostics from an internal credential store or another request's state.
- **AND** Supported provider/model identity, application content and native response values SHALL remain available under their existing contracts.
- **AND** Configured execution attribution SHALL remain independent of logical BYOK observation.
- **AND** Event-local native SSE summaries SHALL remain eligible without catalog-owned attribution. The execution runtime SHALL capture BYOK account attempts in order through the same request-scoped observer as configured fallbacks, and SHALL publish them as a `gateway.execution` overview with the requested selector and native destination identity, without canonical, configured-instance, account or credential identity and without a new collector.
- **AND** Observers registered on a model with `WithAttemptObserver` SHALL remain effective. The runtime's request-scoped capture SHALL replace a request-scoped observer that a caller placed on the request context, as it does for configured calls. Original native metadata SHALL remain opaque and SHALL NOT establish configured provenance.
- **AND** Diagnostic messages SHALL use bounded approved capability names/schema paths and bounded indices/counts, never arbitrary rejected key names, values or serialized bodies.
- **AND** Detailed public attempt evidence SHALL remain owned by its separate contract; this capability SHALL NOT introduce a second metadata/error protocol.

#### Scenario: Provider echoes the rejected key
- **WHEN** a fake direct Anthropic or OpenAI rejection includes the selected dummy API key in authentication-related error material
- **THEN** native summaries in the overview and event-local errors SHALL retain that BYOK echo unless it exactly matches a configured provider/exporter key, without changing Gateway classification or account isolation
- **AND** logger sensitive-field policy and metadata-only exporter exclusions SHALL be tested independently from caller output

#### Scenario: Ordinary application text resembles a key
- **WHEN** supported prompt/output text contains a key-looking string unrelated to authentication material
- **THEN** the response SHALL preserve that content rather than apply token-pattern censorship

#### Scenario: BYOK attempts are captured and published
- **WHEN** a BYOK request's first selected-provider account fails and the second succeeds
- **THEN** the request's capture SHALL hold a failed then a selected attempt, and the unary result or stream finish SHALL carry a `gateway.execution` overview listing them in that order with the first account's native summary

#### Scenario: BYOK attempts are captured but not published
- **WHEN** a BYOK request's captured attempts name a destination other than the requested native provider/model, or outnumber the supplied accounts
- **THEN** the capture SHALL be sealed without publishing a `gateway.execution` overview, and the fixed response or error document SHALL remain unchanged

#### Scenario: Model observers see BYOK attempts
- **WHEN** a BYOK model's fallback chain carries a model-level attempt observer and the request runs
- **THEN** that observer SHALL receive each account attempt, and the published overview SHALL list the same attempts in the same order

### Requirement: Evidence remains independent and provenance-correct
Acceptance SHALL retain independent pinned-client/native-HTTP/service/SDK/race witnesses with honest proof boundaries. Synthetic credential tests SHALL NOT become recorded provider evidence; baseline/parity checks and deferred support SHALL remain explicit.

#### Scenario: BYOK evidence policy
- **WHEN** the delivery's acceptance evidence is collected or summarized
- **THEN** Acceptance SHALL include exact-pinned Vercel HTTP captures, independent Go-client tests without AGPL imports, fake native HTTP requests, protocol test host tests, middleware sink tests and race/lifetime tests.
- **AND** Synthetic credential cases SHALL use dummy values in focused tests, not invented recorded/upstream conformance inputs.
- **AND** Existing authentic provider inputs SHALL remain unchanged.
- **AND** Applicable parity/module/frontend checks SHALL run, with coverage gaps and deferred families/routing explicitly recorded.

#### Scenario: Catalog is inaccessible to BYOK
- **WHEN** a spy catalog that fails on every call accompanies BYOK inference and discovery tests
- **THEN** inference SHALL work from request data and discovery SHALL be explicitly rejected, with zero catalog calls in both cases

#### Scenario: Provider behavior is claimed
- **WHEN** evidence is summarized
- **THEN** fake HTTP and registered-client evidence SHALL be distinguished from live native acceptance and Vercel private-service behavior

### Requirement: Catalog-independent request destination
The BYOK engine SHALL select a supported native provider/model from request data, preserve the native suffix and remain independent of configured catalogs, accounts and defaults.

#### Scenario: Native destination policy
- **WHEN** a host selector processes a BYOK model destination
- **THEN** When invoked by a host selector, the internal BYOK engine SHALL require a provider/model selector in the existing ai-language-model-id header.
- **AND** The selector SHALL be valid UTF-8, have a supported case-sensitive provider prefix before the first slash and a nonempty native-model suffix.
- **AND** Existing HTTP header limits SHALL apply without an additional engine-specific byte ceiling.
- **AND** Vertex selectors SHALL require the explicit publisher specified by the Vertex request-account contract. The native model suffix after any required publisher segment SHALL be preserved, including additional slashes, as model data rather than a URL.
- **AND** Supported providers SHALL be `anthropic`, `openai`, `vertex` and `bedrock`, using direct Anthropic Messages, OpenAI Responses, Claude on Vertex and Bedrock Converse respectively.
- **AND** The selector SHALL NOT resolve configured models, aliases, provider instances, endpoints, defaults or fallback routes.
- **AND** An explicitly submitted `baseURL` on a provider that supports it SHALL be governed by the operator's custom endpoint list; Vertex does not support `baseURL`, and Bedrock accepts only its region-bound native endpoint under gateway-custom-endpoints. No configured provider or catalog SHALL supply an endpoint or account.
- **AND** Advisory native model lists SHALL NOT act as a configured-catalog allowlist.
- **AND** Unknown native models SHALL be decided by the selected native provider without unsolicited inventory or validation calls.

#### Scenario: Native model absent from configured catalog
- **WHEN** a valid anthropic/model-name selector and Anthropic request credentials are supplied
- **THEN** the adapter SHALL receive model-name without consulting any catalog, regardless of whether it is configured internally

#### Scenario: Flat configured alias is supplied
- **WHEN** a BYOK caller names assistant or another selector without a provider/model split
- **THEN** selection SHALL fail before I/O rather than expand a configured alias

#### Scenario: Selector boundaries
- **WHEN** a selector has an empty provider/model component, an unsupported provider or invalid UTF-8
- **THEN** the request SHALL fail with a bounded capability/field diagnostic before provider construction

### Requirement: Vercel-shaped credential ingestion
The host SHALL validate the complete call-level gateway.byok map with ordinary typed Go decoding, including unused accounts, canonical controls, required keys and the selected provider's account count. Only accounts of the selected provider and of the providers named by gateway-request-routing fallback models SHALL become eligible; request and native-header bounds SHALL remain shared.

#### Scenario: Complete credential validation policy
- **WHEN** call-level BYOK controls are decoded before execution
- **THEN** The host SHALL accept only call-level providerOptions.gateway.byok, shaped as a provider-name map of ordered nonempty credential-object arrays.
- **AND** Direct Anthropic and OpenAI accounts SHALL require `apiKey` and accept optional `baseURL`. Vertex and Bedrock accounts SHALL follow their respective request account contracts.
- **AND** OpenAI accounts MAY also contain organization and project; nonempty organization/project SHALL be rejected for Anthropic accounts.
- **AND** Unrelated additive account fields SHALL be ignored by ordinary Go decoding without applying them to native construction.
- **AND** Optional null strings SHALL follow ordinary Go string decoding.
- **AND** For direct accounts, omitted/empty `baseURL` SHALL select the native default; omitted/empty OpenAI `organization`/`project` SHALL remain unset without ambient defaults.
- **AND** Multiple supported provider entries SHALL be accepted and validated, but only the credentials of the header-selected provider and of providers named by `models` entries SHALL be eligible.
- **AND** Empty/missing BYOK or missing credentials for that provider SHALL fail before provider I/O.
- **AND** Once typed account decoding is complete, the selected provider's account count SHALL be checked before local credential validation. An admissible request SHALL validate the entire supplied map, including unused accounts, before execution.
- **AND** Supported provider-map keys SHALL be exactly `anthropic`, `openai`, `vertex` and `bedrock`.
- **AND** Each required API key SHALL be nonempty. The shared provider attempt bound of 8 under gateway-resource-policy SHALL apply to the selected provider's array, and to the composed routed chain under gateway-request-routing, as execution attempt policy rather than JSON grammar; an unused provider array SHALL NOT be rejected for its length.
- **AND** Decoding SHALL use provider-to-account maps and ordinary typed Go decoding without blanket unknown-field rejection.
- **AND** The accepted Gateway controls SHALL be byok plus the routing controls defined by gateway-request-routing, matched as ordinary Go decoding matches struct fields; the supported clients emit the lowercase names.
- **AND** Direct account fields SHALL use the canonical client names `apiKey`, `baseURL`, `organization` and `project`. Vertex account fields SHALL use `project`, `location` and `googleCredentials` with `clientEmail` and `privateKey`.
- **AND** Account struct fields SHALL retain standard Go case-insensitive matching; namespace/map keys and discriminator values SHALL NOT be normalized.
- **AND** Null strings SHALL retain their ordinary Go value, and duplicate members SHALL follow ordinary Go decoding.
- **AND** Malformed earlier duplicate members MAY fail typed decoding even when a later member is valid; no JSON normalization layer SHALL be introduced.
- **AND** The platform request size under gateway-resource-policy SHALL govern BYOK input without separate subtree or per-field byte ceilings.
- **AND** Native HTTP transport SHALL enforce outgoing header validity; request decoding SHALL NOT implement an additional credential/account-header grammar.
- **AND** Existing protected call-header and native-option controls SHALL remain in effect.

#### Scenario: Ordinary account decoding accepts additive fields
- **WHEN** known account fields use ordinary struct-field casing alongside unrelated additive fields
- **THEN** known values SHALL decode normally, additive data SHALL not select credentials/models/transports, and duplicate/null behavior SHALL remain ordinary Go semantics

#### Scenario: Mapping control is inactive or meaningful
- **WHEN** modelMappings is absent, null or an empty list
- **THEN** native construction SHALL use the explicitly selected model
- **WHEN** a nonempty or malformed mapping control is supplied
- **THEN** decoding SHALL reject the unsupported capability before I/O without inspecting nested mapping entries or exposing rejected values

#### Scenario: Native account defaults
- **WHEN** a direct account omits optional configuration or supplies empty optional strings
- **THEN** native endpoint defaults SHALL apply and OpenAI organization/project headers SHALL remain unset, without reading environment variables

#### Scenario: OpenAI account overrides
- **WHEN** an OpenAI account supplies valid organization and project
- **THEN** only that account's native headers SHALL carry them in unary and streaming attempts, not the inference JSON body

#### Scenario: Multiple providers and ordered keys
- **WHEN** the map contains two OpenAI credentials and one Anthropic credential and the header selects openai/model
- **THEN** both entries SHALL validate, only OpenAI keys SHALL be eligible, and their array order SHALL be retained

#### Scenario: Malformed unused entry
- **WHEN** the selected provider's credentials are valid but another supplied entry is malformed
- **THEN** validation SHALL reject the request before any native call

#### Scenario: Account count
- **WHEN** the selected provider's array contains 1 to 8 accounts
- **THEN** otherwise valid input SHALL be accepted
- **WHEN** an unused provider's array contains 9 or more otherwise valid accounts
- **THEN** otherwise valid input SHALL be accepted and those accounts SHALL NOT be eligible
- **WHEN** any supplied array is empty, or the selected provider's array contains more than 8 accounts
- **THEN** the request SHALL fail with the fixed BYOK credentials invalid-request document before I/O, with zero native calls and without echoing the rejected value

#### Scenario: Cancellation during credential admission
- **WHEN** the request is canceled or its deadline expires before or during account validation
- **THEN** validation SHALL stop before starting another account and return the request context's outcome, not a credentials refusal, with no token exchange or inference

#### Scenario: Shared request bound
- **WHEN** a BYOK request is above 1 MiB and within the host route message size
- **THEN** otherwise valid input SHALL reach selection without a separate BYOK byte ceiling
- **WHEN** a BYOK request exceeds the host route message size
- **THEN** the host SHALL reject it before selection, with zero native calls

#### Scenario: Native header validity
- **WHEN** a decoded account contains an invalid outgoing HTTP header value
- **THEN** the native HTTP transport SHALL refuse the attempt before sending the request, using existing fallback/error handling

#### Scenario: Selected provider lacks credentials
- **WHEN** the header selects OpenAI but only Anthropic credentials are supplied
- **THEN** selection SHALL fail without changing provider or checking configured/environment keys

#### Scenario: Fallback model provider accounts become eligible
- **WHEN** the header selects anthropic/x, `models` is ["openai/y"], and byok supplies Anthropic and OpenAI accounts
- **THEN** both providers' accounts SHALL be eligible, each only for its own provider's models, in array order

### Requirement: Unsupported controls fail explicitly
Unsupported credentials, mappings and controls SHALL fail with non-secret diagnostics before I/O. Native options and headers SHALL NOT override the selected account, model or destination. Anthropic server-side fallback inside the selected account's native request is not an override; a hop SHALL be reported only as `servedModelId` under gateway-execution-overview.

#### Scenario: Unsupported-control policy
- **WHEN** BYOK input contains provider, mapping or routing controls
- **THEN** Unsupported provider selection, meaningful modelMappings, Azure/compatible credential families and requested unsupported Gateway controls SHALL fail before provider I/O with actionable diagnostics. Unrelated additive account fields SHALL NOT cause failure. models, order and only SHALL follow gateway-request-routing; every other Gateway control, including providerTimeouts, SHALL remain unsupported.
- **AND** Nested gateway namespaces SHALL NOT be interpreted as credential controls.
- **AND** Native options or body headers SHALL NOT override credential source, destination or the selected model. Anthropic server-side fallback executed by the provider within the selected account and destination SHALL NOT count as such an override.

#### Scenario: Unsupported credential family or mapping
- **WHEN** a request supplies a known but unsupported credential family or modelMappings
- **THEN** it SHALL receive a capability-specific rejection rather than silently ignore the form or use another account

#### Scenario: Canonical credential control
- **WHEN** a request supplies BYOK or another case variant, alone or alongside canonical byok
- **THEN** it SHALL decode as the byok control under ordinary Go decoding, with the last duplicate member winning
- **AND** the call-level gateway namespace, not the member name, SHALL remain the capture boundary: the runtime SHALL remove it before any model, middleware or telemetry

#### Scenario: Routing controls accompany valid BYOK
- **WHEN** valid credentials accompany gateway.order, gateway.only or gateway.models
- **THEN** the request SHALL be routed under gateway-request-routing

#### Scenario: Unsupported control accompanies valid BYOK
- **WHEN** valid credentials accompany gateway.sort, gateway.providerTimeouts or another unsupported control
- **THEN** the request SHALL fail before I/O without suggesting that the control was applied

#### Scenario: Server-side fallback is not an override
- **WHEN** an Anthropic BYOK call to `anthropic/claude-fable-5` sends `fallbacks: [{model: claude-opus-4-8}]` and the provider reports a hop to `claude-opus-4-8`
- **THEN** the native request SHALL use the selected account, destination and model `claude-fable-5`, and the selected attempt SHALL carry `modelId` `claude-fable-5` and `servedModelId` `claude-opus-4-8`

### Requirement: Request-scoped provider construction and control removal
Validated plain accounts SHALL feed explicit native construction without raw-JSON parsing, catalog/configuration/secret lookup or ambient defaults. Request credentials and models SHALL remain request-owned; host controls SHALL be removed before native inference and middleware.

#### Scenario: Construction and ownership policy
- **WHEN** the host prepares request-only native execution
- **THEN** Host selection SHALL decode and validate Gateway controls before passing the provider, native model and plain account configs to construction.
- **AND** Construction SHALL NOT parse raw Gateway JSON.
- **AND** Shared native constructors MAY serve configured and request-only execution, but SHALL receive explicit inputs without performing catalog, configuration or secret lookup.
- **AND** Missing model/accounts or an unsupported provider SHALL fail before native construction.
- **AND** The BYOK selector SHALL construct account-bound models for the request using only the selected supplied accounts and built-in or supported listed custom destinations.
- **AND** It SHALL NOT inherit configured instances or ambient SDK key/base-URL/account defaults.
- **AND** Shared transports SHALL be credential-independent; redirects SHALL NOT forward credentials.
- **AND** The host SHALL remove gateway controls before generic model middleware and native provider options see them, and forward supported matching native options/content/history without using configured-catalog field allowlists or cross-provider intersections.
- **AND** No key-bearing model, credential collection, raw request or request observer SHALL be stored in a global cache, catalog or background refresh service.
- **AND** Models and credential data SHALL follow bounded request execution/cleanup ownership; garbage-collection lifetime SHALL NOT be described as cryptographic zeroization.

#### Scenario: Decoded request owns credentials
- **WHEN** raw Gateway controls are discarded or modified after successful decoding
- **THEN** construction SHALL use the validated request's selected account configuration and authorized destination without rereading those controls

#### Scenario: Native endpoints observe selected credentials
- **WHEN** both provider entries contain distinct dummy keys and the request selects Anthropic
- **THEN** the Anthropic authentication transport SHALL contain only the selected Anthropic key
- **AND** no BYOK map, OpenAI key, platform access token or configured key SHALL enter its native JSON body or headers

#### Scenario: Native content is preserved
- **WHEN** a BYOK request contains supported native options, reasoning/file/tool history or continuation
- **THEN** the chosen adapter SHALL receive its matching ordinary options and supported content unchanged, apart from existing documented provider mappings

#### Scenario: Concurrent customer isolation
- **WHEN** concurrent requests select the same provider/model with different keys
- **THEN** each native request SHALL use only its own key and SHALL NOT mutate shared clients/models

#### Scenario: Cancellation and late setup
- **WHEN** cancellation occurs during native setup or stream delivery
- **THEN** no later credential SHALL start, late results SHALL be cleaned up through bounded ownership/drain and no request credential SHALL be cached

### Requirement: Shared native execution protections
Configured and request-only models SHALL share consumption-backed native protection. Direct Anthropic SHALL preserve valid MCP/history, bounded container skills, request-only bounded container IDs and inert markers. Invalid consumed controls SHALL fail before any account attempt in an all-direct-Anthropic chain, otherwise before the affected direct account's native request. Invalid controls added by per-attempt translation SHALL fail that account before native I/O.

#### Scenario: Native consumption policy
- **WHEN** an Anthropic request-only model receives native options and history
- **THEN** Configured and BYOK construction SHALL share consumption-backed native-option checks applied after per-attempt translation. Direct Anthropic BYOK SHALL also apply them before the first account attempt when every composed destination is direct Anthropic.
- **AND** Anthropic BYOK invocation SHALL validate consumed MCP configuration and provider-owned history under gateway-anthropic-mcp, and validate container skills and container IDs against the gateway-anthropic-skills static bounds, before any account attempt when every composed destination is Anthropic, and otherwise on each Anthropic account before its native request, and again on each account after translation, in both unary and streaming modes.
- **AND** Anthropic BYOK invocation SHALL forward native server-side fallback, an explicit chain (including repeated models) or `"default"`, from the request or from per-attempt translation, to each Anthropic account's native request without a policy, in both unary and streaming modes.
- **AND** Configured candidate policies under gateway-anthropic-server-fallbacks SHALL NOT apply to BYOK, and no client control SHALL grant or apply one.
- **AND** Valid MCP configuration/history, bounded container skills and inert local markers SHALL retain their native semantics.
- **AND** These checks SHALL NOT introduce a provider-field inventory or change the native SDK adapters.

#### Scenario: Native execution control is rejected
- **WHEN** an Anthropic BYOK call supplies invalid consumed MCP configuration/history, or out-of-bounds container skills or container ID
- **THEN** the call SHALL return the existing unsupported-request error without native I/O or any account attempt, and no overview SHALL be published

#### Scenario: Translated execution control is rejected
- **WHEN** per-attempt translation adds invalid consumed MCP configuration, or out-of-bounds container skills or container ID, to an Anthropic BYOK account's options
- **THEN** that account's attempt SHALL fail with the unsupported-request error before its native request

#### Scenario: Valid MCP configuration and history
- **WHEN** an Anthropic BYOK call supplies valid MCP configuration and matching provider-owned history
- **THEN** the native request SHALL preserve them without changing the inference endpoint, model or credential

#### Scenario: Harmless options are preserved
- **WHEN** direct Anthropic BYOK native options contain a bounded container ID, or BYOK options contain inert local MCP markers or protected-looking fields in non-consuming namespaces
- **THEN** the adapter SHALL receive ordinary options without changing the selected model, account or destination

#### Scenario: Server-side fallback is forwarded
- **WHEN** an Anthropic BYOK call sends a chain, including one that repeats a model with different `thinking`, or sends `"default"`, in unary or streaming mode
- **THEN** the selected account's native Anthropic request SHALL carry the fallbacks unchanged, with the explicit server-side fallback beta for a chain or the default beta for `"default"`, at the selected model and destination

#### Scenario: Configured policy does not apply to BYOK
- **WHEN** a configured candidate allows only `claude-opus-4-8` without `allowDefault`, and an Anthropic BYOK call sends a chain naming another model, or `"default"`
- **THEN** the BYOK native request SHALL carry the fallbacks unchanged, as without that configured policy

#### Scenario: Routed accounts forward server-side fallback
- **WHEN** an Anthropic BYOK call sends a chain or `"default"` with `models: ["anthropic/y"]`, or with `models: ["openai/y"]`, in unary or streaming mode
- **THEN** each attempted Anthropic account's native request SHALL carry the fallbacks unchanged with the matching beta, and an OpenAI account's request SHALL carry no server-side fallback

#### Scenario: Translation adds server-side fallback
- **WHEN** per-attempt translation adds fallbacks to an Anthropic BYOK account's options
- **THEN** that account's native request SHALL carry the translated fallbacks with the matching beta

#### Scenario: Configured candidate refuses a container ID
- **WHEN** a configured Anthropic candidate's options, as supplied or after per-attempt translation, contain a non-empty container ID
- **THEN** that candidate's attempt SHALL fail with the unsupported-request error before its native request, without echoing the ID

### Requirement: Ordered credentials reuse default fallback
Ordered request accounts, for the selected model and any routed fallback models, SHALL reuse the default fallback policy without a second retry layer. Attempts SHALL share the deadline and stop after cancellation or commitment; account failures SHALL retain safe native classification without substitution or exactly-once claims.

#### Scenario: Credential fallback policy
- **WHEN** a request-only model executes its ordered account candidates
- **THEN** The host SHALL compose selected-provider credentials with the existing fallback module and its default decider, one request-scoped candidate per key in array order, for the selected provider/model and then for each routed fallback model under gateway-request-routing.
- **AND** Each candidate SHALL be invoked at most once, with native SDK retries disabled and one shared execution deadline.
- **AND** No BYOK-specific rejection decider or HTTP-rejection provenance gate SHALL be introduced.
- **AND** Client SDKs SHALL NOT add an account-retry layer.
- **AND** Retryable API errors and unknown errors SHALL follow the default decider, including its existing context-window exclusion.
- **AND** Non-retryable API errors SHALL stop selection; HTTP 401/403 SHALL NOT receive special eligibility.
- **AND** Native preflight errors SHALL use the adapter's classification.
- **AND** Invalid results and premature stream closure before any part SHALL follow the existing fallback behavior.
- **AND** Cancellation or the shared deadline SHALL stop further attempts.
- **AND** Any first native stream part, including an error part, SHALL commit the candidate; later errors SHALL NOT trigger replay.
- **AND** Stopped or exhausted attempts SHALL retain existing fallback error propagation and privacy-safe ProviderWire classification, without a blanket exhaustion status or exposure of raw joined errors.
- **AND** Native account failures SHALL NOT become Gateway-authentication failures.
- **AND** No configured account, provider without a routed model, another request's key or ambient credential SHALL become eligible.
- **AND** Unknown pre-commit failures may follow provider-side work; no exactly-once execution or charging guarantee SHALL be claimed.

#### Scenario: Retryable failure advances
- **WHEN** the first candidate returns a retryable API error such as a classified 429 or 503 before unary success or any stream part and the second succeeds
- **THEN** the second candidate SHALL run once with the same provider/model and supported request content

#### Scenario: Last account of a model fails before a fallback model
- **WHEN** every account of the selected model fails eligibly and a routed fallback model has accounts
- **THEN** the fallback model's first account SHALL run next with its own provider, model and key

#### Scenario: Non-retryable authentication failure stops
- **WHEN** the first candidate returns a non-retryable 401/403 API error
- **THEN** no later key SHALL be attempted, using the default decider rather than a credential-rotation exception

#### Scenario: Native preflight error follows classification
- **WHEN** OpenAI returns an HTTP-200 initial SSE error, including one after response.in_progress, before exposing any native part
- **THEN** the returned adapter error SHALL be evaluated by the default decider
- **AND** a non-retryable synthesized authentication/permission error SHALL stop without requiring separate HTTP-status provenance

#### Scenario: Unknown failure or invalid stream setup
- **WHEN** a candidate returns an unknown setup error, invalid result or stream closure before any part
- **THEN** advancement SHALL match the existing fallback module under the shared execution deadline

#### Scenario: Context-window exclusion
- **WHEN** a candidate error matches the default decider's existing context-window exclusion
- **THEN** no later candidate SHALL be attempted

#### Scenario: Candidates are exhausted
- **WHEN** every candidate fails with an eligible error
- **THEN** attempts SHALL stop at the supplied array bound and returned errors SHALL follow existing safe classification without configured-account fallback

#### Scenario: Stream is already committed
- **WHEN** any native stream part has been observed, including an initial error part
- **THEN** that candidate SHALL remain selected and subsequent errors or closure SHALL NOT replay the request

#### Scenario: Request is canceled
- **WHEN** request cancellation or the shared deadline becomes observable during selection or an attempt
- **THEN** no later candidate SHALL start and existing bounded cleanup SHALL apply

#### Scenario: Continuation is a separate request
- **WHEN** a subsequent call supplies supported continuation and a new ordered credential array
- **THEN** it SHALL use that request's credentials without implicit persisted account affinity

### Requirement: Request account endpoints
Direct Anthropic and OpenAI `baseURL` values SHALL follow stack-catalog custom endpoint rules; native OpenAI SHALL use HTTPS. Decoding SHALL apply URL form, provider and list checks without DNS to all direct accounts, including unused ones. Failure SHALL use the BYOK credentials category before I/O without echoing the URL. Unset or native-default `baseURL` SHALL use the native endpoint. Vertex SHALL refuse a nonempty `baseURL`, even when listed.

#### Scenario: Bedrock account endpoint
- **WHEN** a supplied Bedrock account has a `baseURL`
- **THEN** it SHALL be evaluated under gateway-custom-endpoints against the derived regional native endpoint only, not the custom list

#### Scenario: Listed endpoint
- **WHEN** an Anthropic account sets a `baseURL` the list holds
- **THEN** the attempt SHALL send only that account's key to that endpoint

#### Scenario: Unlisted endpoint
- **WHEN** any supplied account on a provider that supports custom endpoints sets an unlisted custom `baseURL`, such as `https://169.254.169.254` or `http://llm.example.com`
- **THEN** the call SHALL fail with the BYOK credentials document before any provider request, and the response SHALL NOT contain the URL

#### Scenario: Listed native OpenAI HTTPS endpoint
- **WHEN** a selected OpenAI account sets a valid HTTPS `baseURL` held by the list
- **THEN** the attempt SHALL use the shared model client and send only that account's key to that endpoint

#### Scenario: Plaintext OpenAI account is unused
- **WHEN** a call supplies an OpenAI account with an `http://` base URL even though it selects another provider and the URL matches the list
- **THEN** the entire call SHALL fail with the BYOK credentials document and zero provider requests
- **AND** the response SHALL NOT contain the URL or credentials

#### Scenario: Explicit native endpoint
- **WHEN** an OpenAI account sets `baseURL: https://API.openai.com/v1/` and the list is empty
- **THEN** the account SHALL count as having no `baseURL` and reach the native endpoint

### Requirement: Vertex request accounts
A Cloud request SHALL use only its supplied Vertex accounts for a `vertex/anthropic/<model>` destination. Each account SHALL specify `project`, `location` and `googleCredentials` with `clientEmail` and `privateKey`. Each account SHALL pass local service-account key and destination validation before any account attempt; there is no live validation or discovery.

#### Scenario: Publisher-qualified Vertex selection
- **WHEN** the requested selector or a selector in `gateway.models` starts with `vertex/`
- **THEN** it SHALL have the form `vertex/anthropic/<model>`, with the exact case-sensitive publisher `anthropic` and a nonempty model remainder
- **AND** a missing, empty or unsupported publisher or missing model SHALL produce the existing fixed selector error before account validation or provider I/O; there is no legacy `vertex/<model>` alias or publisher inference
- **AND** only the remainder SHALL reach the native Claude resolver, as model data with any additional slashes preserved and escaped by the adapter
- **AND** unfamiliar model IDs SHALL retain their literal remainder without an implicit `@latest`; curated alias resolution and explicit versions remain owned by the native adapter
- **AND** `byok.vertex`, `order` and `only` SHALL use the provider slug `vertex`; publisher SHALL NOT become a credential field or another account population

#### Scenario: Complete map validation before I/O
- **WHEN** any supplied Vertex account, even an unused one, has missing or malformed required fields, invalid key material, or invalid project or location
- **THEN** the fixed BYOK credentials error SHALL be returned without a token exchange, inference call, attempt overview or submitted values
- **AND** a project SHALL be a safe resource path segment and a location one valid DNS label; no model allowlist or inventory lookup SHALL be used

#### Scenario: Source and destination controls cannot change the account
- **WHEN** an account requests a conflicting credential source or endpoint through a recognized control, including a nonempty `apiKey`, `baseURL`, an explicit operator auth mode, or a token endpoint override in `googleCredentials`
- **THEN** it SHALL receive the fixed BYOK credentials error without I/O, even if the URL is listed or equals the built-in endpoint
- **AND** unrelated additive fields at either account scope SHALL remain inert; no arbitrary input from the credential object SHALL be copied into the key document

#### Scenario: Built-in destinations and isolated transport
- **WHEN** a valid Vertex account is attempted for unary or streaming inference
- **THEN** the service-account assertion SHALL be exchanged only at `https://oauth2.googleapis.com/token`, and the returned bearer token SHALL be used only for that account's Vertex inference
- **AND** Vertex SHALL use the built-in regional, global or US/EU endpoint for that location and the authorized project, with the selected model represented as path data and the resolved Claude model on `:rawPredict` or `:streamRawPredict`
- **AND** the native body SHALL contain the Vertex Anthropic version and supported request data, not Gateway controls, a caller credential, a key document or a direct Anthropic body model
- **AND** neither request SHALL follow redirects, and configured, saved, ambient and other request identities SHALL NOT be consulted

#### Scenario: Vertex native options do not grant direct-provider capabilities
- **WHEN** ordinary supported Anthropic options and content, inert options, or direct-only controls reach a Vertex candidate
- **THEN** existing Vertex option consumption, warnings and refusals SHALL apply; direct Anthropic BYOK rules that forward container controls or server-side fallback SHALL NOT grant those capabilities to Vertex
- **AND** protections SHALL apply to options and history at the scopes the Vertex adapter consumes, before token I/O for that candidate; ignored fields SHALL NOT be treated as control overrides
- **AND** recognized account-substituting or quota-project call headers, including `X-Goog-Api-Key` and `X-Goog-User-Project`, SHALL be refused case-insensitively on Vertex, without denying harmless headers or changing direct-provider policy

### Requirement: Vertex token exchange is attempt-bounded
Vertex token exchange SHALL be lazy and bounded separately from streaming inference under the existing call and attempt lifetimes. A positively identified account-specific OAuth rejection before inference, such as `invalid_grant`, SHALL be eligible for the next composed request candidate under the existing fallback chain. No other failure SHALL gain eligibility from this rule.

#### Scenario: Token exchange rejection before dispatch
- **WHEN** the first locally valid account gets an OAuth `invalid_grant` rejection and the next account can execute
- **THEN** the first account SHALL send no inference, count as a failed attempt, and the next account SHALL be attempted once in order
- **AND** the result or SSE finish SHALL show the observed failed and selected attempts, with a fixed safe exchange summary rather than a native inference status or Gateway authentication error
- **AND** when all eligible attempts fail, the existing provider failure envelope and observed attempts SHALL be returned without special exhaustion status or any shared-account attempt

#### Scenario: No exchange eligibility on an unrelated failure
- **WHEN** the call is canceled, local policy refuses the request, the exchange fails for a reason not classified as an account rejection, or inference itself returns a refusal
- **THEN** caller cancellation, local policy and provider failures SHALL keep their own existing classifications and fallback rules
- **AND** an unrelated OAuth 400 or opaque exchange error SHALL NOT gain retry eligibility; if deriving the OAuth code from the response body, only the exact `error` member and exact string code SHALL be considered, not case variants or a description
- **AND** a recognized retryable OAuth service response, such as 503, SHALL retain retry eligibility without appearing as an inference status
- **AND** in particular an actual nonretryable inference HTTP 401 or 403 SHALL stop the chain even if its body resembles an OAuth error

#### Scenario: Cancellation and stream commitment
- **WHEN** cancellation or the request deadline wins while an exchange is blocked
- **THEN** neither a late successful token nor a failed exchange SHALL cause inference or a later attempt
- **AND** token work and cleanup SHALL be tied to the request and bounded; returning a stream from setup SHALL NOT cancel the selected stream's account before SSE processing ends
- **WHEN** unary success or the first provider stream part has been observed, including an error part
- **THEN** failure, interruption or downstream rejection SHALL NOT start another account; the selected stream's committed errors SHALL retain the existing event-local native error behavior
- **AND** if the downstream closes while the selected native response is still open, the native response and attempt context SHALL be released without another account's token exchange or inference

#### Scenario: Concurrent accounts do not share tokens
- **WHEN** concurrent requests use different service-account keys for the same selector while an operator account is configured, or a later request repeats a credential
- **THEN** verification of the assertions and observed inference bearer values SHALL show that each exchange and model used only its own request's key
- **AND** no token, token source, key-bearing model or background refresh SHALL persist across requests

### Requirement: Vertex attempts remain request-attributed
Vertex BYOK SHALL use the existing observed-attempt and capture contracts without creating account or catalog identity. The account slug and model SHALL match the composed and observed candidate; returned native identity and opaque metadata SHALL remain independent.

#### Scenario: Requested and native identity stay separate
- **WHEN** a mixed routed request attempts a Vertex account
- **THEN** observed request and fallback selectors in execution and routing evidence SHALL retain the full `vertex/anthropic/<model>` route
- **AND** a matched physical attempt SHALL report `provider: vertex`, `publisher: anthropic` and the bare native model ID separately, only if observation matches the composed chain; non-Vertex attempts SHALL omit publisher
- **AND** the evidence SHALL show only observed outcomes, with no canonical model, provider instance, project, location, account identifier or credential; selection SHALL NOT imply stream completion
- **AND** supported native response model, content, options, warnings, usage and metadata SHALL retain their existing semantics

#### Scenario: OAuth diagnostics and capture are separate from native output
- **WHEN** fake token responses contain dummy private keys, assertions, tokens or untrusted diagnostics
- **THEN** the token material SHALL NOT reach public diagnostics, attempt capture, logs, metric labels or metadata-only exports
- **AND** ordinary native inference values and native failure summaries SHALL follow the existing independent capture and configured-key-only summary rules, without request-derived credential filtering or rewriting caller-owned request metadata

### Requirement: Bedrock request account shape
A Bedrock request account SHALL supply a nonblank `accessKeyId` and `secretAccessKey`, with optional `region`. The entire map, including unused accounts, SHALL be validated before any attempt. Temporary AWS credentials SHALL NOT be supported in this contract.

#### Scenario: Regional static account
- **WHEN** a request supplies a Bedrock account with a valid explicit lowercase AWS region or omits the region
- **THEN** that exact explicit region, or `us-east-1` for an omitted, empty or null region, SHALL control both the regional AWS Bedrock Runtime HTTPS authority and the `bedrock` signing scope
- **AND** account byte values SHALL NOT be trimmed or supplied by a default, and region SHALL NOT be derived from the model or ARN, process environment or operator configuration
- **AND** the model suffix, including a profile ARN's slash, SHALL remain model data passed as one escaped native URI parameter

#### Scenario: Invalid or conflicting account
- **WHEN** a supplied Bedrock account, used or not, lacks either required key, has blank keys or an invalid explicit region, or supplies a nonempty `apiKey`, `organization` or `project`, an explicit `credentialProvider`, or an active or malformed `modelMappings`
- **THEN** the call SHALL fail in the existing BYOK credentials category before native I/O and SHALL NOT expose any submitted values

#### Scenario: Submitted session token
- **WHEN** a supplied Bedrock account contains `sessionToken` under ordinary Go field matching, including null or empty values
- **THEN** the whole call SHALL return a fixed unsupported-session-token message in the existing BYOK credentials error envelope, without echoing the token or signing without it
- **AND** this SHALL apply to unused accounts and duplicate members, including a typed Bedrock array replaced by a later member, without changing ordinary typed decoding of unrelated fields

### Requirement: Only the request Bedrock account can sign
Bedrock BYOK SHALL be available only on namespace ProviderWire to verified Cloud callers granted request-account access. Each eligible attempt SHALL use its own request's static account and region, the existing deadline and default fallback policy, with no lookup, persistence, refresh or AWS credential substitution.

#### Scenario: Access is unchanged
- **WHEN** an allowlisted Cloud service, a self-hosted caller or a stack-catalog caller sends Bedrock BYOK controls
- **THEN** the existing access-specific refusal SHALL apply, and configured calls without BYOK SHALL continue to use their configured account
- **WHEN** a caller supplies Bedrock BYOK through Chat Completions or Messages, or asks for BYOK discovery
- **THEN** the controls SHALL NOT grant inference access or discovery on those paths

#### Scenario: Ordered account attempts
- **WHEN** two accounts for the same Bedrock selector differ by credentials or region and the first has a retryable pre-commit failure
- **THEN** the second SHALL use its own pair and regional endpoint under the same logical call and deadline
- **AND** a nonretryable 401/403, cancellation, unary success or first native stream part SHALL stop advancement; SDK or transport retries SHALL NOT replay a signed request
- **AND** subsequent routed destinations SHALL use only the accounts supplied for that request and provider

#### Scenario: Concurrent or later requests use the same selector
- **WHEN** tenants independently submit accounts for the same model, including with a configured Bedrock instance for that model and conflicting ambient AWS settings
- **THEN** each attempt SHALL use only its selected request account; neither workload identity, ambient credentials/token/endpoint, configured or saved-catalog accounts nor another request's credentials SHALL be eligible
- **AND** late setup or stream cleanup SHALL NOT retain credentials or allow a new attempt after cancellation

### Requirement: Bedrock BYOK preserves native accounting and observed identity
Bedrock requests SHALL use the same consumption-backed options, transport protection and supported Converse results as configured Bedrock. The logical call SHALL name the original selector; observed attempts SHALL name the `bedrock` slug and native model suffix without account or instance provenance.

#### Scenario: Bedrock success after an eligible failure
- **WHEN** a Bedrock request succeeds in unary or streaming mode after a failed account attempt
- **THEN** existing Gateway execution and routing metadata SHALL reflect only actual, matching observed attempts in order, and the selected response SHALL retain supported native identity, content, warnings, metadata, and normalized and raw usage
- **AND** failed-account usage SHALL NOT be added to selected results; there SHALL be no extra logical observation, metric account label or claim of exactly-once charging

#### Scenario: Bedrock options and capture
- **WHEN** native options are supplied or translated and the request is observed with or without operator capture
- **THEN** options consumed as credential, endpoint or mapped-request overrides SHALL fail before native I/O; ordinary supported options and other providers' behavior SHALL remain intact
- **AND** the raw call-level BYOK controls SHALL NOT reach native options, middleware or sinks; Bedrock-native diagnostics SHALL follow gateway-attempt-failure-evidence
