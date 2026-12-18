# Gateway Configured Discovery

## Purpose

Define authenticated, bounded discovery of explicitly configured route candidates, independent Go and TS consumer access, and the distinction between configured possibilities and runtime evidence.

## Requirements

### Requirement: Explicit configured route projection
Configured-access-authorized discovery SHALL expose ordered canonical public rows with typed aliases, primary and ordered fallback facts, without generation, inferred candidates or substitution of native identity.

#### Scenario: Vertex publisher remains distinct from discovery identities
- **WHEN** an authorized consumer reads a configured Vertex primary or fallback
- **THEN** its candidate SHALL include the publisher in `publisher`, keep `provider` as `vertex` and keep the bare native model ID in `providerModelId`
- **AND** the Go Grafana client and TypeScript configured discovery helper SHALL retain the publisher; non-Vertex candidates SHALL retain their existing shape

#### Scenario: Explicit configured route projection policy
- **WHEN** the activated Gateway enforces this contract
- **THEN** Configured-access-authorized `GET` on the plugin `config` route SHALL return one row per visible canonical model, in ascending canonical-ID order, retaining its public `id` and `specification.modelId`, specification version `v4`, provider `grafana` and existing name/description. Each command-configured row SHALL include `gateway: {aliases, primary: {providerInstance, provider, providerModelId}, fallbacks: [{providerInstance, provider, providerModelId}]}`. Alias and fallback order SHALL preserve configuration; empty aliases and fallbacks SHALL be `[]`. Aliases SHALL remain callable without appearing as separate rows. `providerModelId` SHALL identify the configured native invocation model, never a public selection ID or response identity. Ordinary catalog entries without candidate metadata SHALL omit the extension rather than infer it.

#### Scenario: Alias and mixed-provider candidates are inspected
- **WHEN** an authorized caller discovers an alias for a route with an Anthropic primary and an OpenAI fallback
- **THEN** one canonical row SHALL expose its explicit aliases, primary and ordered fallbacks with provider-instance/provider/providerModelId facts
- **AND** its public specification SHALL NOT be replaced with a native candidate or response identity

#### Scenario: Direct compatible route is inspected
- **WHEN** a configured compatible provider has an explicit providerName or uses its constructor default
- **THEN** its candidate SHALL expose the effective adapter/provider identifier, configured instance reference and exact configured invocation model ID
- **AND** discovery SHALL NOT derive these values from canonical middleware or provider responses

#### Scenario: No inference is needed
- **WHEN** discovery projects explicitly listed routes
- **THEN** their metadata SHALL come from configuration, without provider generation, streaming, inventory enumeration or credential checks to determine listed candidate facts

### Requirement: Configured alias and fallback presence
Alias and fallback order SHALL preserve configuration; empty aliases and fallbacks SHALL be `[]`. Aliases SHALL remain callable without appearing as separate rows.

#### Scenario: Configured alias and fallback presence
- **WHEN** a direct configured route has no aliases or fallbacks
- **THEN** discovery SHALL encode both as [] while any configured alias remains callable but not a separate row

### Requirement: Configured invocation identity and absent candidate facts
`providerModelId` SHALL identify the configured native invocation model, never a public selection ID or response identity. Ordinary catalog entries without candidate metadata SHALL omit the extension rather than infer it.

#### Scenario: Configured invocation identity and absent candidate facts
- **WHEN** an ordinary catalog entry supplies no candidate metadata and another route reports a different native response model
- **THEN** the ordinary entry SHALL omit gateway and the configured route SHALL retain its configured invocation model ID

### Requirement: Account-authorized projection excludes credential sources
Discovery SHALL require configured-account authorization before listing and project only request-visible route/candidate facts. Explicit keys, secret references, caller credentials and unrelated account state SHALL not enter the projection; ordinary authorized identifiers SHALL remain available.

#### Scenario: Account-authorized projection excludes credential sources policy
- **WHEN** the activated Gateway enforces this contract
- **THEN** Discovery SHALL authenticate and require configured-account access before listing and SHALL pass the request context to the existing model lister. It SHALL project only entries and candidate facts visible at the same account/route boundary as resolution, without supplementing a scoped list from global configuration. The explicit projection SHALL exclude API keys, environment/secret credential references, signing/workload credential material, caller-auth headers and unrelated account/provider state. Authorized route, candidate, provider-instance, provider and model identifiers SHALL NOT be categorically concealed. This feature SHALL NOT introduce account provisioning or a new policy engine.

#### Scenario: Scoped host listing matches resolution
- **WHEN** a host decorator restricts a request to one route and its configured candidates
- **THEN** discovery SHALL contain only that route's canonical row, aliases and authorized facts, consistent with resolution
- **AND** another request's entries SHALL NOT enter the projection or retained shared state

#### Scenario: Known credential sources are configured
- **WHEN** provider configuration contains distinct dummy API keys, secret references and unrelated provider entries
- **THEN** discovery SHALL expose only the approved visible route/candidate fields, without those credential sources or unrelated entries
- **AND** ordinary key-looking display strings and authorized provider/model identifiers SHALL remain intact

#### Scenario: Authentication fails
- **WHEN** the platform rejects a discovery request before it reaches the plugin
- **THEN** no catalog listing or provider work SHALL occur, and the Gateway SHALL NOT be required to produce the response

#### Scenario: Authenticated BYOK discovery
- **WHEN** a platform-verified user or service-account caller with BYOK access in `cloud` mode requests the plugin `config` route
- **THEN** the host SHALL return HTTP 400 with type invalid_request_error, code invalid_request, param null and a fixed message that catalog discovery is unsupported for BYOK
- **AND** it SHALL NOT list or resolve the catalog, return an empty success, enumerate providers or perform inference

#### Scenario: Authentication still precedes unsupported operation
- **WHEN** a discovery request lacks a verified delegated identity or its identity is refused
- **THEN** the request SHALL fail before the application returns an authenticated unsupported-operation response or lists the catalog

### Requirement: Authorized discovery identities and policy scope
Authorized route, candidate, provider-instance, provider and model identifiers SHALL NOT be categorically concealed. This feature SHALL NOT introduce account provisioning or a new policy engine.

#### Scenario: Authorized discovery identities and policy scope
- **WHEN** an authorized route uses a key-looking provider-instance or model identifier
- **THEN** discovery SHALL retain that identifier without introducing account provisioning or a new policy engine

### Requirement: Atomic discovery resource and consistency limits
Configuration loading SHALL validate route semantics before readiness: at most 1,024 callable public IDs including aliases, 8 candidates per route (the shared provider attempt bound), 128 aliases per route and 2,048 UTF-8 bytes per identity/display string. Public IDs SHALL follow the shared header-safe grammar and 320-byte bound. Required identities and names SHALL be nonblank; strings SHALL be valid UTF-8; optional description SHALL preserve existing empty/absent semantics.

#### Scenario: Server policy dimensions reach their boundaries
- **WHEN** a configured catalog reaches an exact public-ID, candidate, alias or string ceiling
- **THEN** configuration loading SHALL accept it if semantic constraints hold
- **WHEN** any policy dimension exceeds its ceiling by one
- **THEN** configuration loading SHALL fail before readiness

#### Scenario: Invalid routes fail startup
- **WHEN** configuration contains invalid IDs, duplicate aliases/candidate tuples, canonical/alias collisions or blank required identifiers
- **THEN** startup SHALL fail before serving requests or provider inference
- **AND** response building SHALL NOT repeat those checks

#### Scenario: Configured catalog exceeds the former response budget
- **WHEN** a valid configured discovery document exceeds 1 MiB after JSON encoding and escaping
- **THEN** the server SHALL serve every visible configured row without a discovery response-size rejection

#### Scenario: Consumers do not duplicate configuration policy
- **WHEN** a document fits the consumer byte budget and decodes into its typed metadata
- **THEN** the consumer SHALL retain supplied facts without checking route semantics, uniqueness or numeric configuration policy
- **WHEN** the document exceeds the consumer byte budget by one
- **THEN** the consumer SHALL fail without returning any rows

#### Scenario: Escaped lone surrogates use standard JSON semantics
- **WHEN** a display or candidate string contains an escaped lone UTF-16 surrogate
- **THEN** Go SHALL decode it as U+FFFD and TS SHALL retain its standard decoded UTF-16 value

#### Scenario: Client receives a late type error
- **WHEN** a bounded document contains valid initial rows followed by a field that cannot decode into its declared type
- **THEN** configured access SHALL fail atomically without exposing the initial rows

### Requirement: Configured candidate and public namespace uniqueness
Duplicate IDs/aliases/candidate tuples, canonical/alias collisions and unknown provider references SHALL fail startup. Candidate tuple uniqueness SHALL use provider-instance plus model ID; distinct instances of the same provider/model SHALL remain valid.

#### Scenario: Configured candidate and public namespace uniqueness
- **WHEN** two route candidates use the same model ID on distinct instances of the same provider
- **THEN** startup SHALL allow those candidates but reject a repeated provider-instance/model tuple or a public namespace collision

### Requirement: Complete server discovery projection without byte cap
The discovery handler SHALL project the complete visible configured catalog without revalidating route semantics or imposing a discovery response-byte cap. Hosts supplying custom listers SHALL own catalog validity before serving. The response SHALL retain closed credential-safe fields and consistent canonical public specifications by construction. No path SHALL truncate strings or collections.

#### Scenario: Complete server discovery projection without byte cap
- **WHEN** a valid visible configured catalog encodes above the former 1 MiB budget
- **THEN** the handler SHALL return all rows and complete strings without revalidation or truncation; custom lister validity SHALL remain host-owned

### Requirement: Independent bounded typed discovery decoding
Consumers SHALL decode typed metadata without duplicating server ID, nonblank-string, cardinality, uniqueness or route-consistency policy. They SHALL independently bound raw UTF-8 JSON reads before decoding: Go defaults to a configurable 4,194,304 bytes (4 MiB); the TS helper defaults to and supports at most 4,194,304 bytes (4 MiB), allowing smaller positive safe-integer maxBytes values. Byte overflow, malformed JSON and type-decoding errors SHALL return no partial catalog.

#### Scenario: Independent bounded typed discovery decoding
- **WHEN** a Go or TS configured document exceeds its selected byte bound or contains a late type error
- **THEN** the consumer SHALL return no catalog without duplicating startup route policy

### Requirement: Standard discovery JSON string semantics
Standard JSON string and duplicate-member semantics SHALL apply: Go normalizes escaped lone UTF-16 surrogates to U+FFFD, while TS retains the decoded UTF-16 value. Lossless cross-client identity agreement SHALL NOT be claimed for such escapes.

#### Scenario: Standard discovery JSON string semantics
- **WHEN** a bounded discovery document contains an escaped lone UTF-16 surrogate and a duplicate JSON member
- **THEN** standard decoder semantics SHALL apply, with Go U+FFFD normalization and TS UTF-16 retention rather than a lossless identity claim

### Requirement: Bounded TS companion access on the existing route
The existing copyable typed TS discovery helper SHALL read configured facts from authenticated /config using explicit platform credential headers, bounded reads, ordinary recognized-field decoding and deterministic cleanup. It SHALL not be a new package/endpoint or grant account access, switch credentials, cache catalogs or invoke inference.

#### Scenario: Bounded TS companion access on the existing route policy
- **WHEN** the activated Gateway enforces this contract
- **THEN** The repository SHALL provide a documented, typechecked and deterministically tested copyable `fetchConfiguredModels({baseURL, headers, fetch, signal, maxBytes})` consumer helper retaining typed configured-route facts from the existing authenticated `/config` document. It SHALL NOT be a new published TS package or endpoint. The helper SHALL preserve an HTTP(S) API-prefix base URL, reject URL credentials/query/fragment, use explicit platform credential outer headers, issue one GET, refuse redirects, honor abort, check success and JSON media type, bound reads incrementally and validate the entire raw UTF-8 JSON document and recognized model/extension fields before return. It SHALL ignore unrelated unknown additive fields rather than expose arbitrary configuration. It SHALL release/cancel reader resources on success or failure and SHALL NOT embed auth headers or arbitrary response bodies in errors, cache catalogs, switch credentials or invoke inference.
- **AND** Stock exact-pinned `getAvailableModels()` SHALL remain tested as compatible normalized discovery listing canonical rows and stripping the extension, including aliases and provider choices. It SHALL NOT be presented as an access path for these facts; known alias IDs SHALL remain callable. The helper SHALL accept ordinary rows with absent/null gateway; a non-null extension with a JSON shape or field type incompatible with ConfiguredRoute SHALL fail the complete document. It SHALL NOT check route semantics.

#### Scenario: Both TS discovery surfaces are demonstrated
- **WHEN** the registered Gateway client and shipped helper read the same configured response
- **THEN** normalized discovery SHALL preserve its existing public fields and discard gateway extras
- **AND** the helper SHALL expose the canonical public ID and typed aliases/primary/fallbacks through an executable documented access expression

#### Scenario: TS bounded read is interrupted
- **WHEN** the byte cap is crossed, the caller aborts, the transport fails or the response is invalid
- **THEN** the helper SHALL release/cancel its body reader and return no document, without retry or inference

#### Scenario: Endpoint attempts credential forwarding
- **WHEN** discovery redirects to another endpoint
- **THEN** the helper SHALL refuse the redirect without sending credentials to the redirect target

#### Scenario: Helper cannot grant configured access
- **WHEN** the helper is used with user or service-account credentials in `cloud` mode
- **THEN** it SHALL surface the non-success discovery response without switching credentials/endpoints or returning an empty catalog

### Requirement: TS discovery URL and bounded transport validation
The helper SHALL preserve an HTTP(S) API-prefix base URL, reject URL credentials/query/fragment, use explicit selected platform credential outer headers, issue one GET, refuse redirects, honor abort, check success and JSON media type, bound reads incrementally and validate the entire raw UTF-8 JSON document and recognized model/extension fields before return. It SHALL ignore unrelated unknown additive fields rather than expose arbitrary configuration.

#### Scenario: TS discovery URL and bounded transport validation
- **WHEN** the helper receives an API-prefix URL and a response with unknown additive fields
- **THEN** it SHALL issue one authenticated nonredirecting GET, validate recognized fields and raw UTF-8 within the byte bound, and ignore unrelated additive fields

### Requirement: TS discovery reader cleanup and safe errors
The TS helper SHALL release/cancel reader resources on success or failure and SHALL NOT embed auth headers or arbitrary response bodies in errors, cache catalogs, switch credentials or invoke inference.

#### Scenario: TS discovery reader cleanup and safe errors
- **WHEN** a discovery body read aborts or fails midway
- **THEN** the helper SHALL release/cancel the reader and return a safe error without body/auth leakage, caching, credential switching or inference

### Requirement: Stock TS normalized discovery support boundary
Stock exact-pinned `getAvailableModels()` SHALL remain tested as compatible normalized discovery listing canonical rows and stripping the extension, including aliases and provider choices. It SHALL NOT be presented as an access path for these facts; known alias IDs SHALL remain callable.

#### Scenario: Stock TS normalized discovery support boundary
- **WHEN** stock getAvailableModels reads configured aliases and provider choices
- **THEN** it SHALL strip the gateway extension while known aliases remain callable; guidance SHALL NOT claim stock access to configured facts

### Requirement: TS configured extension type checking
The helper SHALL accept ordinary rows with absent/null gateway; a non-null extension with a JSON shape or field type incompatible with ConfiguredRoute SHALL fail the complete document. It SHALL NOT check route semantics.

#### Scenario: TS configured extension type checking
- **WHEN** one row has null gateway and another has a non-null extension with an invalid field type
- **THEN** null gateway SHALL be accepted but the incompatible extension SHALL fail the complete document without route-semantic checks

### Requirement: Independent evidence and honest support guidance
Configured discovery SHALL retain independent Go/TS/server/protocol-test-host tests, module boundaries and honest support guidance. Successful/denied discovery SHALL assert no inference; BYOK user and service-account discovery in `cloud` mode SHALL be authenticated but unsupported without catalog lookup.

#### Scenario: Independent evidence and honest support guidance policy
- **WHEN** the activated Gateway enforces this contract
- **THEN** This feature SHALL ship startup route-policy tests, server complete-projection tests and independent Go/TS malformed/type-error/oversized/boundary tests, immutable catalog tests, raw HTTP/schema tests and exact-pinned client/protocol-test-host discovery tests. Successful and denied discovery tests SHALL assert zero native inference requests. The TS example SHALL be registered in the existing ProviderWire workspace's typecheck/test commands, and Go client tests SHALL remain independent of AGPL implementation imports.
- **AND** Guidance SHALL distinguish configured candidates from actual attempts/response identity, stock TS normalized discovery from helper access, and configured-account visibility from catalog-independent BYOK execution. Scoped fakes and test-signed platform tokens SHALL NOT be presented as deployed customer isolation or live platform authorization proof. Operator telemetry configuration SHALL remain independent of developer discovery; no discovery feature SHALL enable payload capture or new topology labels. Applicable catalog/discovery/client specs, docs/navigation, parity and module checks SHALL ship with the feature.

#### Scenario: Command proves access without generation
- **WHEN** raw HTTP, the TS helper and Go ListModels as an internal service in `cloud` mode, and pinned TS normalized discovery as a service account in `self-hosted` mode, exercise configured direct and fallback aliases through the protocol test host
- **THEN** normalized row compatibility and configured access SHALL be proven with intended authentication and zero native inference calls

#### Scenario: Current Cloud fixture is documented
- **WHEN** deterministic protocol-test-host tests authenticate as a user or service account in `cloud` mode
- **THEN** discovery SHALL be rejected without catalog access and inference SHALL require BYOK
- **AND** no `cloud` mode fixture SHALL preserve a user-to-configured-account behavior as a compatibility requirement

### Requirement: Discovery test registration and module-independent delivery
The TS example SHALL be registered in the existing ProviderWire workspace's typecheck/test commands, and Go client tests SHALL remain independent of AGPL implementation imports. Applicable catalog/discovery/client specs, docs/navigation, parity and module checks SHALL ship with the feature.

#### Scenario: Discovery test registration and module-independent delivery
- **WHEN** the configured discovery feature is validated from the ProviderWire workspace
- **THEN** the TS example SHALL participate in typecheck/tests, Go tests SHALL avoid AGPL imports, and applicable specs/docs/parity/module checks SHALL ship

### Requirement: Discovery support and production evidence boundaries
Guidance SHALL distinguish configured candidates from actual attempts/response identity, stock TS normalized discovery from helper access, and current startup-configured/internal-account visibility from request-scoped BYOK construction. Scoped fakes and test-signed platform tokens SHALL NOT be presented as deployed customer isolation or live platform authorization proof.

#### Scenario: Discovery support and production evidence boundaries
- **WHEN** guidance describes static configured discovery exercised through the protocol test host
- **THEN** it SHALL distinguish helper access, configured possibilities and current visibility from runtime attempts, BYOK execution and deployed isolation or platform authorization proof

### Requirement: Discovery remains independent from operator capture
Operator telemetry configuration SHALL remain independent of developer discovery; no discovery feature SHALL enable payload capture or new topology labels.

#### Scenario: Discovery remains independent from operator capture
- **WHEN** a developer reads configured candidates with operator payload capture disabled
- **THEN** discovery SHALL remain available without enabling capture or new topology labels

### Requirement: Catalog route discovery
A catalog route's `config` SHALL preserve the parent catalog's explicitly listed models with the configured route projection: canonical rows, aliases, primary and fallbacks, with each provider name as the provider instance and its provider slug as the provider: an `openai-compatible` provider's `providerName` when set, otherwise its type. It SHALL construct no model and contain no key, secure value name or object metadata. The successful document SHALL use `Cache-Control: no-store`.

#### Scenario: Catalog with two models
- **WHEN** a caller with catalog access requests the catalog's `config`
- **THEN** the document SHALL list both models in ascending canonical-ID order, in the same shape as namespace route discovery

#### Scenario: Registered clients discover a catalog
- **WHEN** the pinned TypeScript client and the Go client use the catalog route as their base URL
- **THEN** each SHALL list the catalog's models without client changes

#### Scenario: Compatible provider in a catalog
- **WHEN** a catalog model's primary is an `openai-compatible` provider named `local` with `providerName: acme`
- **THEN** its candidate SHALL list provider instance `local` and provider `acme`, as namespace route discovery does for an operator provider

#### Scenario: Saved Bedrock provider with explicitly listed models
- **WHEN** an authorized caller discovers a valid catalog with a listed Bedrock target
- **THEN** its JSON SHALL include the configured alias and candidate with provider `bedrock`, the named instance and the exact backend ID or ARN, without any credential evidence
- **AND** that row SHALL NOT imply successful AWS listing, inference access, or availability of unlisted selectors; the listed row itself SHALL NOT cause an AWS request

#### Scenario: No configured models
- **WHEN** a caller with catalog access requests `config` for a valid catalog with no listed models and no provider serving unlisted models
- **THEN** the response SHALL be `200` with `{"models":[]}`, with no provider requests

#### Scenario: Catalog has an enabled provider
- **WHEN** a caller requests `config` for a catalog with a `serveAllModels` provider whose listing is supported
- **THEN** discovery SHALL also list qualified selectors from that provider's saved account inventory, subject to eligibility and the discovery limits

#### Scenario: Inventory contains a blocked or shadowed selector
- **WHEN** an inventory ID is blocked for its provider, is invalid for unlisted invocation, or forms a qualified selector that violates the existing public-ID syntax or length bound or matches a listed ID or alias
- **THEN** discovery SHALL NOT add a row for that ID and SHALL preserve any listed route. The public-ID discovery check SHALL NOT restrict direct invocation

#### Scenario: Anthropic model list of the same catalog
- **WHEN** a caller with catalog access requests the catalog route's `v1/models` with `anthropic-version`
- **THEN** the paginated Anthropic response SHALL draw from the IDs that `config` lists for the same catalog revision, plus a separate entry for each alias, using the same listing admission, bounds and inventory cache

#### Scenario: OpenAI model list of the same catalog
- **WHEN** a caller with catalog access requests the catalog route's `v1/models` without `anthropic-version`
- **THEN** the unpaginated OpenAI response SHALL draw from the same IDs and aliases, using the same listing admission, bounds and inventory cache

#### Scenario: Qualified row projection
- **WHEN** discovery adds a qualified selector
- **THEN** the row's ID and specification model ID SHALL be that selector, with one primary identifying the same provider instance, slug, and literal backend ID as invocation, and no aliases or fallbacks

#### Scenario: Bedrock inventory with a blocked or qualified-looking alias
- **WHEN** an opted-in provider returns a safe ID or ARN from a complete or partial inventory
- **THEN** discovery SHALL append it only if its literal qualified selector meets normal invocation policy, including the Bedrock block key, and does not shadow a listed ID or alias
- **AND** discovery SHALL NOT remove explicit rows on denial, exhaustion or cancellation of optional work

#### Scenario: Configured Vertex primary or fallback
- **WHEN** a configured discovery row contains a Vertex primary or fallback
- **THEN** the candidate SHALL expose `provider: vertex`, `publisher: anthropic`, and the unchanged bare `providerModelId` as separate facts
- **AND** candidates for other provider types SHALL omit the publisher

### Requirement: Catalog provider discovery is bounded and best effort
Discovery SHALL use the checked catalog's keys and bounded listing transport only for opted-in providers with a supported listing adapter. It SHALL check the cache before admitting probe runs: at most one per catalog and four per process, separate from health and inventory actions. It SHALL probe at most eight providers within two seconds and preserve listed rows within the 1,024-ID budget including aliases. Invocation SHALL NOT depend on inventory.

#### Scenario: Listing is unavailable or incomplete
- **WHEN** a provider fails, returns a partial listing, or a discovery budget is exhausted
- **THEN** discovery SHALL still return all configured rows and any eligible IDs already collected within the budget, without upstream error details

#### Scenario: Inventory echoes a key
- **WHEN** an untrusted listing ID or continuation cursor contains a saved key, its header form, or a decoded credential field from any known Vertex account in the checked parent
- **THEN** discovery SHALL NOT publish the ID or follow that cursor
- **AND** protection SHALL be local to listing in that catalog, not a reason to contact any additional provider or cache credential material

#### Scenario: Discovery is busy
- **WHEN** another discovery for the catalog is active or the process-wide discovery slots are occupied
- **THEN** discovery SHALL return configured rows and any eligible cached rows
- **AND** discovery SHALL NOT occupy a health or provider inventory action slot

#### Scenario: Concurrent discovery can use warm inventory
- **WHEN** all eligible provider inventories are cached and another discovery occupies an admission slot
- **THEN** discovery SHALL return the eligible cached rows alongside configured rows without taking a slot or contacting a provider

#### Scenario: Catalog includes Vertex without inventory
- **WHEN** an eligible Vertex mapping is unavailable or a Vertex probe has no usable listing
- **THEN** discovery SHALL preserve configured Vertex rows and listing for other providers
- **AND** if no mapping is available for the location it SHALL NOT probe that Vertex instance

#### Scenario: Future Vertex inventory contains an effectively blocked ID
- **WHEN** a qualifying publisher listing returns a row that maps to an effectively blocked ID
- **THEN** discovery SHALL omit the qualified row using the same blocklist checks as unlisted invocation

### Requirement: Short catalog discovery inventory cache
Discovery SHALL cache complete and partial inventories (Bedrock: complete only, including empty) for 30 seconds keyed by namespace, catalog name, resource version and provider instance. No inventory with a failed page or without a verified revision SHALL be cached. The in-process cache SHALL retain at most 128 entries, evicting expired entries before the oldest. Health and inventory actions SHALL remain live and uncached.

#### Scenario: Repeated discovery
- **WHEN** the same catalog revision is discovered before its cacheable provider inventory expires
- **THEN** discovery SHALL reuse that inventory without contacting that provider again

#### Scenario: Catalog changes or inventory expires
- **WHEN** discovery sees a new resource version or an expired entry
- **THEN** discovery SHALL obtain inventory on demand using the current catalog, including its current key

#### Scenario: Rotated accounts, same names in other tenants or incomplete inventory
- **WHEN** Bedrock discovery sees an unverified revision, a different namespace, a different catalog resource version, a different instance, or only a partial, failed or cancelled prior result
- **THEN** it SHALL NOT use that prior inventory as a cache hit for this request

### Requirement: Qualified Vertex discovery requires observed and mapped inventory
Within existing discovery limits, discovery SHALL use the saved identity and fixed publisher endpoint to list Vertex only for opted-in instances with a documented model mapping for their location. Each qualified hint SHALL require an observed Anthropic publisher row or same-revision cached evidence and a documented mapping to an exact Claude invocation ID at the saved location. It SHALL use bounded pagination only as needed.

#### Scenario: Server observes an eligible model
- **WHEN** unlisted serving is enabled and an observed row maps unambiguously to a documented Claude ID for the saved location
- **THEN** catalog `config` SHALL publish `<instance>/anthropic/<model>` with candidate provider `vertex`, publisher `anthropic`, the bare provider model ID and the unchecked publisher hint description

#### Scenario: Project data does not substantiate an exact ID
- **WHEN** no listing row is observed, a row or version is ambiguous, or the model is not documented for the saved location
- **THEN** discovery SHALL omit the unsubstantiated hint, retain the configured rows and not restrict manual invocation
- **AND** neither the generic publisher `versionId` nor a documented picker example without listing evidence SHALL produce a row

#### Scenario: Opt-out, shadow or blocklist
- **WHEN** unlisted serving is off, a configured ID or alias shadows the selector, or the instance blocks the literal or resolved model ID in the Anthropic publisher
- **THEN** discovery SHALL omit the unlisted row
- **AND** it SHALL check these conditions for mapped IDs before allocating probe slots
- **AND** when no eligible ID remains it SHALL NOT exchange a token or contact the publisher endpoint for that instance

#### Scenario: Vertex publisher page contains a cursor but no rows
- **WHEN** the publisher listing returns a usable ProtoJSON object with a safe continuation cursor and no publisher rows
- **THEN** discovery SHALL follow the cursor within the existing bounds only if an eligible ID is still missing

#### Scenario: Vertex inventory contains an effectively blocked ID
- **WHEN** a mapped ID is blocked by the named Vertex instance's exact or resolved-ID comparison
- **THEN** discovery SHALL omit the qualified row, using the same blocklist checks as unlisted invocation

#### Scenario: Cached inventory and rotation
- **WHEN** another request uses the same verified revision, or the account is rotated or the destination edited
- **THEN** only a cache hit for the exact namespace, catalog, revision and instance MAY avoid a new probe; old-revision inventory SHALL NOT be used after the update

### Requirement: Operator discovery of qualified selectors

After configured-account authorization, operator `/config` SHALL preserve listed rows and add eligible unshadowed selectors from opted-in providers' inventory within the discovery budget, without constructing models. Added rows SHALL use the qualified stack-catalog projection. Discovery SHALL NOT expose keys, secret references, blocklists, upstream errors or inventory IDs containing a key or its header form.

#### Scenario: Operator inventory contains eligible, blocked and shadowed IDs
- **WHEN** an authorized caller discovers an operator catalog with an opted-in provider that returns those IDs
- **THEN** discovery SHALL skip blocked IDs, IDs or full selectors that fail the shared public-ID rule, and selectors shadowed by a listed ID or alias
- **AND** added rows SHALL use the qualified selector as public and specification ID, and one primary with the same instance, slug and literal backend ID as invocation, without aliases or fallbacks

#### Scenario: Operator catalog is listed-only or caller lacks configured access
- **WHEN** no operator provider opts in or the caller lacks configured-account authorization
- **THEN** the request SHALL make no provider inventory requests

### Requirement: Bounded operator discovery inventory

Operator discovery SHALL reuse stack discovery's listing transport, bounds and short inventory cache rules, using startup-validated destinations and cache keys scoped to the current startup catalog and provider instance. It SHALL check the cache before admitting missing inventories, with at most one operator probe run at a time independent of stack discovery and admin actions. The response SHALL retain `Cache-Control: no-store`; invocation SHALL NOT depend on inventory.

#### Scenario: Repeated discovery
- **WHEN** an authorized caller discovers the same startup catalog within 30 seconds of a cached listing
- **THEN** discovery SHALL reuse that inventory without contacting the provider again
- **AND** the cache SHALL keep at most 128 entries and SHALL NOT store a listing if a requested page failed

#### Scenario: Concurrent discovery can use warm inventory
- **WHEN** all eligible provider inventories are cached and the operator probe slot is occupied
- **THEN** discovery SHALL return the eligible cached rows without taking a slot or contacting a provider

#### Scenario: Inventory is unavailable or discovery is busy
- **WHEN** provider listing fails, discovery hits a resource bound, or the operator discovery slot is occupied
- **THEN** discovery SHALL still return all listed rows and any eligible IDs collected within the two-second, eight-provider and 1,024-total-public-ID limits (including aliases), without upstream error details
