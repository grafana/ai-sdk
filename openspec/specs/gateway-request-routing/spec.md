# gateway-request-routing Specification

## Purpose
Let authorized Gateway callers route one request across their own authorized models and providers with the Vercel Gateway `models`, `order` and `only` controls, without adding destinations or a second request dialect.

## Requirements

### Requirement: Routing control grammar
The Gateway SHALL accept call-level `providerOptions.gateway.models`, `order` and `only` as arrays of nonempty strings, decoded with ordinary Go JSON decoding, including its case-insensitive field matching and last-duplicate-wins members. An absent, null or empty `models` or `order` SHALL mean the control is absent. Array values SHALL be compared exactly, without case folding or trimming. Controls at any other scope SHALL remain ordinary namespaces.

#### Scenario: Pinned client controls reach selection
- **WHEN** the registered TypeScript Gateway client or the Go Grafana client sends `models`, `order` and `only`
- **THEN** the selector SHALL receive them unchanged from the request body, with no custom request dialect or header

#### Scenario: Malformed control
- **WHEN** `models`, `order` or `only` is not an array, or contains a non-string, a null or an empty string
- **THEN** the call SHALL fail with the fixed routing-controls document and zero provider requests

#### Scenario: Case variant control name
- **WHEN** a caller sends `Models` or `ONLY`
- **THEN** ordinary Go JSON decoding SHALL match it to the `models` or `only` control

#### Scenario: Conditional models entry
- **WHEN** a `models` entry is an object such as `{ "model": ..., "when": ... }`
- **THEN** the call SHALL fail with the fixed routing-controls document, matching upstream's rejection of conditional entries on non-decision requests

#### Scenario: Controls never reach models
- **WHEN** a routed call invokes any candidate
- **THEN** the candidate's options, middleware and telemetry SHALL NOT contain `models`, `order`, `only` or any other call-level `gateway` member

### Requirement: Supported control set
For configured access, the accepted controls SHALL be `models`, `order` and `only`. For BYOK access, they SHALL be `byok`, `models`, `order` and `only`. Any other control, including `providerTimeouts`, SHALL fail with the fixed unsupported-control document before provider I/O. Control names SHALL match as ordinary Go JSON decoding matches struct fields.

#### Scenario: Unsupported Vercel control
- **WHEN** either access mode sends `sort`, `has`, `providerTimeouts`, `zeroDataRetention`, `disallowPromptTraining`, `user`, `tags`, `caching`, `serviceTier`, `quotaEntityId` or `idempotencyKey`
- **THEN** the call SHALL fail with the unsupported-control document and SHALL NOT silently ignore the control

#### Scenario: Credential control from a configured caller
- **WHEN** a configured caller sends `byok`
- **THEN** the call SHALL fail with the unsupported-control document, with zero catalog resolutions and zero provider requests

#### Scenario: Unsupported control document
- **WHEN** the unsupported-control document is written
- **THEN** its message SHALL list the supported controls and SHALL NOT echo the rejected control's name or value

### Requirement: Model fallback composition
The effective chain SHALL be the requested model's candidates followed by each `models` entry's candidates, in array order. Each model's candidates SHALL keep that model's own order after filtering and preference. Later models SHALL be attempted only through the existing fallback decider, after every remaining candidate of earlier models.

#### Scenario: Configured primary and fallback model
- **WHEN** the requested route has candidates A1 and A2, `models` names route B with candidate B1, and A1 and A2 fail eligibly before commitment
- **THEN** candidates SHALL run once each in the order A1, A2, B1

#### Scenario: Primary succeeds
- **WHEN** the requested model's first candidate is selected
- **THEN** no `models` entry SHALL be invoked

#### Scenario: Noneligible failure stops the chain
- **WHEN** a candidate fails with an error the default decider does not retry
- **THEN** no later candidate of the same or a later model SHALL run

#### Scenario: Each call starts from its own chain
- **WHEN** two calls to the same route carry different routing controls
- **THEN** each call SHALL use only its own composed order, and the route's configured order SHALL remain unchanged for calls without controls

### Requirement: Exclusive provider filter
When `only` is present, each model's candidates SHALL be restricted to those whose provider slug appears in `only`, before preference is applied. A model with no remaining candidates SHALL be skipped. An empty `only` SHALL exclude every candidate.

#### Scenario: Filter removes a provider
- **WHEN** a route has openai then anthropic candidates and `only` is `["anthropic"]`
- **THEN** only the anthropic candidate SHALL be invoked

#### Scenario: Filter skips a whole model
- **WHEN** the requested route has only openai candidates, `models` names an anthropic-backed route and `only` is `["anthropic"]`
- **THEN** the chain SHALL start with the fallback route's anthropic candidate

#### Scenario: Filter excludes every candidate
- **WHEN** `only` leaves no candidate in any model, including when `only` is empty
- **THEN** the call SHALL fail with the fixed no-candidates document and zero provider requests

### Requirement: Provider preference
When `order` is present, each model's remaining candidates whose provider slug appears in `order` SHALL move to the front in `order`'s sequence. Candidates sharing a slug, and candidates whose slug is not listed, SHALL keep their configured relative order. `order` SHALL NOT remove candidates.

#### Scenario: Preference reorders without filtering
- **WHEN** a route has candidates openai, anthropic and compatible-x, and `order` is `["anthropic"]`
- **THEN** the attempt order SHALL be anthropic, openai, compatible-x

#### Scenario: Filter then preference
- **WHEN** `only` is `["anthropic", "openai"]` and `order` is `["openai"]` on a route with anthropic, compatible-x and openai candidates
- **THEN** the attempt order SHALL be openai, anthropic

#### Scenario: Unlisted slug
- **WHEN** `order` or `only` names a slug that no candidate has
- **THEN** the slug SHALL have no effect and SHALL NOT fail the call by itself

### Requirement: Provider slug identity
A candidate's provider slug SHALL be the `provider` value that configured discovery and `gateway.routing` report for it, meaning the provider type or the configured compatible provider name. For BYOK, it SHALL be the selector's provider prefix. Provider instance names SHALL NOT act as slugs. The `gateway.execution` overview SHALL also report the slug, except that Mantle attempts SHALL use `bedrock-mantle.responses`.

#### Scenario: Instance name is not a slug
- **WHEN** `only` names a configured provider instance rather than its provider
- **THEN** that instance's candidates SHALL be excluded unless their provider slug also matches

#### Scenario: Mantle routing slug differs from execution attribution
- **WHEN** an authorized request selects a Mantle candidate through `only: ["bedrock-mantle"]`
- **THEN** the routing summary SHALL report `bedrock-mantle` and the execution attempt SHALL report `bedrock-mantle.responses`

### Requirement: Repeated models and candidates
A `models` entry that resolves to a model already in the chain, including the requested model or the same route through an alias, SHALL be skipped. A candidate whose provider instance and backend model already appear earlier in the composed chain SHALL be skipped. BYOK selectors SHALL be compared exactly.

#### Scenario: Alias of the requested route
- **WHEN** `models` names an alias of the requested route
- **THEN** the route's candidates SHALL appear once

#### Scenario: Shared candidate across routes
- **WHEN** two routes in the chain share a provider instance and backend model
- **THEN** that destination SHALL be attempted at most once per call

### Requirement: Authorized destinations only
Routing SHALL use only destinations the caller can already select directly. Configured callers SHALL name listed public route IDs, aliases or eligible qualified selectors from their catalog. Every candidate SHALL use its startup-resolved account and endpoint. Controls SHALL NOT otherwise supply credentials, endpoints, provider instances, backend model IDs or another access mode's accounts.

#### Scenario: Backend model ID named as a fallback
- **WHEN** a configured caller's `models` entry names a backend model ID or provider instance that is not a listed ID, alias or eligible qualified selector
- **THEN** the call SHALL fail with the fixed fallback-model-not-found document and zero provider requests

#### Scenario: BYOK selector from a configured caller
- **WHEN** a configured caller's `models` entry is a `provider/model` string that is not a listed ID, alias or eligible qualified selector
- **THEN** it SHALL be treated as an unknown fallback model, and no request account SHALL be constructed

#### Scenario: Configured route from a BYOK caller
- **WHEN** a BYOK caller's `models` entry names a configured public route ID or alias
- **THEN** it SHALL be decoded only as a BYOK selector, and no configured account SHALL become eligible

### Requirement: BYOK fallback models
For BYOK access, each `models` entry SHALL be a `provider/model` selector with the same grammar as the requested selector. Its candidates SHALL be the caller's supplied accounts for that provider, in array order. `order` SHALL have no effect within a BYOK model, which has one provider. No configured or system credential SHALL be used as a fallback.

#### Scenario: Cross-provider BYOK fallback
- **WHEN** the requested selector is `anthropic/x`, `models` is `["openai/y"]`, `byok` supplies one key for each, and the Anthropic attempt fails eligibly
- **THEN** the OpenAI account SHALL be attempted with model `y` and only its own key

#### Scenario: Fallback provider without accounts
- **WHEN** a `models` entry names a supported provider for which `byok` supplies no accounts
- **THEN** the call SHALL fail with the fixed BYOK credentials document and zero provider requests

#### Scenario: Invalid fallback selector
- **WHEN** a BYOK `models` entry has no provider/model split, an unsupported provider or an empty model
- **THEN** the call SHALL fail with the fixed BYOK selector document and zero provider requests

### Requirement: Upfront routing diagnostics
Routing failures that are known from the request and the caller's catalog SHALL be decided before any provider request. Malformed controls, unknown fallback models, filters that exclude every candidate and composed chains above the attempt bound SHALL each use their own fixed document, which never echoes supplied values.

#### Scenario: Unknown fallback model
- **WHEN** a configured `models` entry is not a public route ID or alias
- **THEN** the response SHALL be HTTP 404 model_not_found with the fixed fallback-model-not-found message

#### Scenario: Deterministic diagnostics
- **WHEN** a request has several routing problems at once
- **THEN** the same request SHALL always fail with the same one fixed document

#### Scenario: Diagnostics carry no overview
- **WHEN** a routing diagnostic ends the call
- **THEN** no execution overview or routing metadata SHALL be published, because no candidate was invoked

### Requirement: Composed chain attempt bound
The composed chain, after filtering and skipping repeats, SHALL contain at most the shared bound of 8 provider attempts. A longer chain SHALL fail before any provider request and SHALL NOT be truncated.

#### Scenario: Chain at and above the bound
- **WHEN** the composed chain has 8 candidates, or 9 candidates
- **THEN** the first SHALL run normally and the second SHALL fail with the fixed attempt-bound document and zero provider requests

### Requirement: Unchanged execution without routing controls
Without `models`, `order` or `only`, listed configured calls SHALL use their startup-composed route model, unlisted configured calls SHALL construct just their one eligible candidate, and BYOK calls SHALL use their selected provider's accounts.

#### Scenario: Plain configured call
- **WHEN** a configured caller invokes a listed route without gateway controls
- **THEN** the call SHALL invoke the prebuilt route with its configured order and no per-request candidate or fallback construction
- **AND** only the logical observer chain SHALL be applied for the call, after selection

### Requirement: One logical chain per routed call
A routed call SHALL run all physical attempts beneath one logical middleware chain, applied after selection. Its logical identity SHALL be the requested model's canonical public ID for configured calls, and the requested selector for BYOK calls. Fallback models SHALL NOT become the logical identity or add logical observations.

#### Scenario: Fallback model serves the call
- **WHEN** a routed configured call is served by a `models` entry's candidate
- **THEN** logical logs, metrics and Agent Observability SHALL record one call under the requested route's canonical ID

#### Scenario: Private physical records
- **WHEN** a routed configured call attempts candidates from two routes
- **THEN** each attempt SHALL produce one private physical record with its composed candidate index, provider instance and backend model, correlated with the one logical call

### Requirement: Candidate-native request semantics across routed attempts
Every routed attempt SHALL receive the same mapped call options and read only its own native namespace through the existing per-attempt translation and native validation. The Gateway SHALL NOT intersect, translate or drop namespaces because candidates differ, and SHALL NOT refuse mapper-supported content because the chain is routed.

#### Scenario: Heterogeneous attempts consume their own options
- **WHEN** a routed chain spans Anthropic, OpenAI and compatible candidates, and the request carries per-provider reasoning and tool options at supported scopes
- **THEN** each fake native request SHALL contain only the values its adapter consumes from its own namespace, at the same scopes as a direct call

#### Scenario: Supported content through a routed chain
- **WHEN** a supported tool, file, reasoning or structured-output request is routed with `models`
- **THEN** it SHALL be admitted under the same protections as a direct or configured-fallback call

### Requirement: Routed commitment and ownership
Routing SHALL reuse the existing fallback selection: a unary result or the first stream part commits a candidate, and no later candidate SHALL run after commitment. Cancellation, the shared deadline, bounded cleanup and the absence of replay or exactly-once claims SHALL be unchanged.

#### Scenario: Committed stream error
- **WHEN** a routed stream's selected candidate emits an error part, first or later
- **THEN** the error SHALL be relayed in order and no later model or provider SHALL run

#### Scenario: Cancellation during a routed chain
- **WHEN** the request is canceled while an attempt is in progress
- **THEN** no later attempt SHALL start and the abandoned attempt SHALL be cleaned up within the existing drain bound

### Requirement: Routing observation independence
Routing metadata returned to the caller SHALL NOT depend on server observability capture settings. Consumer middleware around the Go Grafana client SHALL observe returned routing and native metadata through its own configuration. Server capture policy SHALL NOT strip returned routing or provider data.

#### Scenario: Metadata-only server capture
- **WHEN** a routed call runs with server payload capture disabled
- **THEN** the caller's response SHALL carry the same routing, execution and native metadata as with capture enabled

### Requirement: Routing evidence and support boundary
Evidence SHALL use both registered clients against the real command with fake native providers, and SHALL assert actual native requests and attempt order. Synthetic routing faults SHALL stay in focused tests, not recorded fixtures. Vercel service behavior SHALL be reported as design reference, separately from pinned-client compatibility evidence.

#### Scenario: Both clients route through the command
- **WHEN** configured-only, request-only and combined routing scenarios run through the pinned TypeScript client, in unary and streaming modes, for configured and BYOK access, and one routed success and one diagnostic per access mode also run through the Go client
- **THEN** each client SHALL observe the expected attempt order, native requests, routing metadata and diagnostics, and the request-body differential SHALL prove the Go client sends the same controls as the pinned client

#### Scenario: Account boundary evidence
- **WHEN** BYOK and configured callers each send controls naming the other population's destinations
- **THEN** tests SHALL prove that no credential, account or endpoint of the other population was used, and SHALL NOT present fake accounts as BYOK provisioning proof

#### Scenario: Support boundary is documented
- **WHEN** a reader compares this Gateway with Vercel's service
- **THEN** the Gateway documentation SHALL state the supported controls, slug identity, the absence of system-credential fallback for BYOK, and the refused controls

### Requirement: Logical chain applied after selection
Selection SHALL return the selected model with its logical identity and no logical observers. The execution runtime SHALL apply the logical observer chain exactly once per call, after selection returns and before the model is invoked, for configured, routed, stack-catalog and BYOK selections alike. Each selection SHALL name its source, `operator-catalog`, `stack-catalog` or `request-byok`, and the source SHALL choose the observer configuration.

#### Scenario: Every selection path is observed once
- **WHEN** a configured call, a routed configured call, a stack-catalog call and a BYOK call each run once
- **THEN** each SHALL traverse each logical observer exactly once, with the observer configuration of its source

#### Scenario: Selection without a known source
- **WHEN** a selector returns a selection whose source has no observer configuration
- **THEN** the call SHALL fail as internal with zero provider requests

#### Scenario: Selection built per request
- **WHEN** a selector builds a new model for each request, with credentials scoped to that request
- **THEN** each call SHALL invoke its own request's model under the logical chain of its source, and no credential SHALL enter logical logs, metric labels or Agent Observability metadata

### Requirement: Qualified unlisted operator selectors

On both selection paths, after listed lookup misses, split `<instance>/<model-id>` at the first slash. Both the full selector and suffix SHALL meet the shared public-ID rule. The instance SHALL have `serveAllModels` enabled and SHALL NOT block the suffix. Use the full selector as canonical ID and the suffix as backend ID, with only that instance's startup-resolved account and destination. Selection SHALL NOT consult inventory.

#### Scenario: Qualified selector uses the named account
- **WHEN** a caller requests `team-openai/org/new-model` and the named provider opts in
- **THEN** it SHALL select `org/new-model` with `team-openai`'s startup-resolved account and destination only

#### Scenario: Listed ID or alias matches a qualified selector
- **WHEN** a listed ID or alias matches the request
- **THEN** the listed route SHALL win on both paths

#### Scenario: Blocked, disabled or malformed unlisted selector
- **WHEN** there is no listed match and the request names a blocked ID, an unknown or disabled instance, or a missing or invalid selector or suffix
- **THEN** the call SHALL fail as model not found without constructing a candidate or contacting a provider
- **AND** an ineligible unlisted `gateway.models` entry SHALL fail with the existing unknown fallback-model error before any provider request

#### Scenario: Prefix or case differs from a blocked ID
- **WHEN** a valid selector's backend ID has a blocked ID as a proper prefix or differs only in case
- **THEN** the blocklist SHALL NOT prevent selecting that ID

### Requirement: No implicit fallback or policy grant for unlisted operator models

An unlisted selector SHALL resolve to one candidate and SHALL NOT inherit listed fallbacks or native option grants. An unlisted Anthropic candidate SHALL have no opt-in to container skills or server-side fallback. A caller MAY explicitly add fallback models using `gateway.models` under the usual routing rules. The blocklist SHALL apply to language-model routing, not to provider-hosted tool options that name their own model.

#### Scenario: Listed model targets the same backend
- **WHEN** an unlisted selector names the same backend ID and provider instance as a differently named listed model with fallbacks or grants
- **THEN** selecting the unlisted ID alone SHALL use exactly one candidate without the listed fallbacks or grants

#### Scenario: Explicit unlisted fallback
- **WHEN** a `gateway.models` entry is an eligible unlisted selector
- **THEN** routing SHALL include its single candidate subject to existing filtering, ordering and deduplication
