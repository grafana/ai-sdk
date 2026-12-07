# gateway-stack-catalog-runtime Specification

## Purpose
Define how the Gateway builds and selects models from one stored stack catalog and its decrypted provider keys, for one request, without operator configuration or server-held keys.

## Requirements

### Requirement: Stack-catalog selection input
A stack-catalog selection SHALL be built from three inputs: one catalog's spec, its decrypted secure values keyed by provider name, and the catalog's name. It SHALL also use the requested model ID and the call's `gateway` controls. It SHALL read no other catalog, operator catalog entry, operator provider, plugin setting or ambient credential. Its source SHALL be `stack-catalog`.

#### Scenario: Catalog call
- **WHEN** a stack-catalog selection succeeds
- **THEN** the selection SHALL have source `stack-catalog`, the requested model's canonical ID in the catalog, and the catalog's name

#### Scenario: Operator catalog has the same model ID
- **WHEN** the operator catalog and the stack catalog both define `assistant` with different providers
- **THEN** a stack-catalog selection of `assistant` SHALL attempt only the stack catalog's candidates, with the stack catalog's keys

### Requirement: Stored catalog checked on every request
Every stack-catalog selection SHALL check the stored spec with the stack-catalog provider policy, the custom endpoint list, the shared catalog shape checks and the key check, before resolving a model. A spec that fails, or a provider whose decrypted value is missing, empty or invalid for its required credential format, SHALL fail the call with the catalog configuration category before any provider request. The failure SHALL NOT carry check messages, spec identifiers or key values.

#### Scenario: Stored catalog fails the checks
- **WHEN** a stored spec has an unknown provider type or an alias collision
- **THEN** the call SHALL fail with the catalog configuration category and its fixed document, with zero provider requests

#### Scenario: Provider without a decrypted key
- **WHEN** a catalog provider has no decrypted value, or an empty one
- **THEN** the call SHALL fail with the catalog configuration category, with zero provider requests

#### Scenario: Bedrock bundle fails stored validation
- **WHEN** the platform supplies a malformed decrypted value for a saved Bedrock instance, even if admission previously saw a valid secure name
- **THEN** selection, configured discovery and check actions SHALL fail with the fixed catalog configuration category, without attempting inference, probing inventory, or looking up alternative credentials

#### Scenario: Failure does not echo the catalog
- **WHEN** a check fails on a spec whose provider and model names and keys are sentinel values
- **THEN** no sentinel SHALL appear in the response, the logs, the metrics or Agent Observability

#### Scenario: Catalog edited between requests
- **WHEN** a catalog is valid for one request and invalid for the next
- **THEN** the first SHALL succeed and the second SHALL fail with the catalog configuration category

#### Scenario: Endpoint no longer listed
- **WHEN** a stored catalog's custom `baseURL` is not in the current list
- **THEN** the call SHALL fail with the catalog configuration category, with zero provider requests

### Requirement: Only needed candidates are constructed
A stack-catalog selection SHALL construct provider models only for the candidates its composed attempt chain contains. Those come from the requested model and any `gateway.models` entries, filtered by `only` and ordered by `order`. It SHALL NOT construct candidates of other catalog models, and SHALL keep no built model after the call.

#### Scenario: Catalog with many models
- **WHEN** a catalog defines 50 models and a call requests one model with one fallback
- **THEN** exactly two provider models SHALL be constructed

#### Scenario: Only filter excludes candidates
- **WHEN** a call requests a model with an `anthropic` primary and an `openai` fallback and sends `only: ["openai"]`
- **THEN** only the `openai` candidate SHALL be constructed

### Requirement: Stack-catalog routing and fallback
Stack-catalog selections SHALL resolve canonical IDs and aliases within the catalog first, then try an eligible unlisted selector. They SHALL apply `models`, `order` and `only` and ordered fallback with the same rules, errors, deduplication and attempt bound as operator-catalog selections, and provider slugs SHALL be derived as for operator providers: an `openai-compatible` provider's `providerName` when set, otherwise the provider type.

#### Scenario: Alias call
- **WHEN** a call requests an alias of a catalog model, even if it has the form of an unlisted selector
- **THEN** the selection SHALL use that model's canonical ID and candidates

#### Scenario: Listed ID looks like an unlisted selector
- **WHEN** a call requests a listed ID that also has the form of an unlisted selector
- **THEN** the selection SHALL use the listed model and its configured candidates

#### Scenario: Unknown model
- **WHEN** a call requests an ID that is neither a listed ID, an alias, nor an eligible unlisted selector in the catalog
- **THEN** the call SHALL fail with `404 model_not_found`, with zero provider requests

#### Scenario: No configured models
- **WHEN** a valid catalog call has no listed models and does not name an eligible unlisted selector
- **THEN** the call SHALL fail with the existing model not found category (`404 model_not_found`), without constructing a candidate, using another catalog, or contacting a provider

#### Scenario: Unknown models entry
- **WHEN** a `gateway.models` entry names no listed model, alias or eligible unlisted selector in the catalog
- **THEN** the call SHALL fail with model not found and the fallback-model reason, with zero provider requests

#### Scenario: Primary fails and the fallback succeeds
- **WHEN** the primary candidate fails with a fallback-eligible error and the fallback succeeds
- **THEN** the call SHALL succeed with two provider requests; for ProviderWire the overview SHALL list both attempts

#### Scenario: Composed chain above the bound
- **WHEN** routing controls compose more than 8 candidates
- **THEN** the call SHALL fail with the attempt-bound document, with zero constructed models and zero provider requests

#### Scenario: Compatible provider slug
- **WHEN** a catalog has an `openai-compatible` provider with `providerName: acme` and a call sends `only: ["acme"]`
- **THEN** the selection SHALL keep that provider's candidates, and `only: ["openai-compatible"]` SHALL exclude them

### Requirement: BYOK controls refused on stack catalogs
A stack-catalog selection SHALL refuse `gateway.byok` and any other unsupported control with the unsupported gateway control category, before checking the stored catalog and before any provider request. It SHALL never fall back to the operator catalog, server-held provider keys or ambient credentials.

#### Scenario: Request brings BYOK accounts
- **WHEN** a stack-catalog call sends valid `gateway.byok` accounts
- **THEN** the call SHALL fail with the unsupported gateway control document, with zero provider requests

#### Scenario: Catalog provider key is missing and the operator has one
- **WHEN** a stack catalog's provider has no decrypted key and the operator catalog has a provider of the same type with a key
- **THEN** the call SHALL fail with the catalog configuration category, and the operator key SHALL NOT be used

### Requirement: Stack-catalog execution overview
A stack-catalog ProviderWire call SHALL publish the same execution overview as an operator-catalog call: the requested ID, the canonical model ID, and each attempt's provider name, provider type and backend model ID. Chat calls SHALL NOT publish that overview.

#### Scenario: Direct success
- **WHEN** a stack-catalog ProviderWire call succeeds on its primary candidate
- **THEN** the overview SHALL list one selected attempt with the catalog's provider name as provider instance

### Requirement: No private attempt records for stack catalogs
Stack-catalog calls use customer-owned keys, and like BYOK calls they SHALL write no private physical attempt records. For ProviderWire the execution overview returned to the caller SHALL provide per-attempt evidence.

#### Scenario: Fallback on a stack catalog
- **WHEN** a stack-catalog call's primary fails and its fallback succeeds
- **THEN** no physical attempt record SHALL be written, and a ProviderWire response's overview SHALL list both attempts

### Requirement: Catalog language-model route
A catalog route's `language-model` call SHALL select from its parent catalog as a stack-catalog selection: the parent's spec, the decrypted values the platform passed with the request, keyed by provider name, and the parent's name. The Gateway SHALL keep no catalog, key or built model between requests, so the next request after a catalog edit uses the edited catalog and keys.

#### Scenario: Decrypted key reaches the provider
- **WHEN** a catalog route call selects a model of an `anthropic` provider
- **THEN** the native request SHALL carry that provider's decrypted value as its API key

#### Scenario: Catalog edited between requests
- **WHEN** a provider's key or a model's primary changes, and the platform passes the new object and values
- **THEN** the next call SHALL use the new key or model

#### Scenario: Unary and streaming calls
- **WHEN** a registered client calls a catalog route with the catalog as its base URL, unary or streaming
- **THEN** the response SHALL use the same ProviderWire format as a namespace route call

### Requirement: Health checks use only a saved catalog
The health action SHALL accept no body or query parameters. It SHALL use only the checked parent catalog's spec and decrypted keys, applying the same stored-catalog checks, endpoint policy and resolved destinations as selection before any probe. It SHALL NOT run on save, use caller-supplied credentials, or consult another catalog or ambient credentials.

#### Scenario: Invalid stored catalog
- **WHEN** the saved catalog fails shape, endpoint policy or decrypted key checks
- **THEN** the whole check SHALL return a fixed catalog configuration error (`424`) with no provider requests

#### Scenario: User supplies a draft
- **WHEN** a valid caller submits a body or query parameters to the health action
- **THEN** the request SHALL fail with a fixed `400` before any provider requests

### Requirement: Health checks use provider model listings
The action SHALL use only supported read-only provider model listings, not inference. A valid listing response SHALL confirm that the listing request was accepted, and only an exact match on the configured backend model ID SHALL count as listed for providers whose listings report backend model IDs. A Vertex publisher listing SHALL NOT establish target statuses. A match SHALL NOT attest to inference, quota, billing, or capability support.

#### Scenario: Catalog has primary and fallback models
- **WHEN** a catalog has primary and fallback targets sharing a provider with a supported listing
- **THEN** both SHALL be evaluated independently using the same listing traversal for that provider, not a call per model

### Requirement: Closed health results for the saved catalog
On an accepted check the response SHALL be non-cacheable `200` JSON with `providers` mapping provider names to statuses, and `models` mapping canonical model IDs to a `primary` status and ordered `fallback` statuses. Statuses SHALL use only `ok`, `invalidKey`, `unknownModel`, `unreachable`, `refused`, and `notChecked`. The provider map SHALL also allow `partial` for Bedrock only. Aliases SHALL NOT produce separate model entries.

#### Scenario: Catalog without providers
- **WHEN** a health check targets a stored catalog that has no providers
- **THEN** it SHALL return the fixed catalog configuration error (`424`) without contacting any provider

#### Scenario: Provider with no configured targets
- **WHEN** a health check probes a connected non-Bedrock provider that is neither a primary nor a fallback of any configured model
- **THEN** it SHALL check the first listing page with the same provider outcomes as other providers, SHALL NOT request another page, and SHALL NOT emit any target statuses for that provider

#### Scenario: Accepted native listing
- **WHEN** an official non-Bedrock, non-Vertex endpoint returns a valid model listing
- **THEN** its provider status SHALL be `ok` and listed targets SHALL be `ok`
- **AND** unmatched targets SHALL be `unknownModel` only if the listing is complete, otherwise `notChecked`

#### Scenario: Accepted listing on a custom endpoint
- **WHEN** an allowed custom endpoint returns a valid listing
- **THEN** its provider and listed targets SHALL be `ok`, but unmatched targets SHALL be `notChecked` because completeness is not assured

#### Scenario: Listing fails before any valid page
- **WHEN** the provider returns `401`, denies or throttles the request, or fails at the transport level or with an upstream server error
- **THEN** the provider status SHALL be `invalidKey`, `refused`, or `unreachable` respectively, and the corresponding targets SHALL be `notChecked`

#### Scenario: Custom endpoint does not implement listing
- **WHEN** an allowed custom endpoint responds with `404`, `405`, or `501` to its listing request
- **THEN** its provider and all corresponding targets SHALL be `notChecked`

#### Scenario: Later page fails
- **WHEN** a non-Bedrock listing fails after at least one valid page
- **THEN** the provider and the already observed targets SHALL remain `ok` and unobserved targets SHALL be `notChecked`

### Requirement: Health is bounded and secret-safe
The action SHALL limit providers, pages, decoded bytes, concurrency, and elapsed time, including response reads, and apply per-catalog and process-wide admission limits. It SHALL NOT follow redirects, retry failed probes, or queue refused runs. Health responses and telemetry SHALL NOT include key material, outbound URLs, or upstream bodies, headers, or error text.

#### Scenario: Work exceeds the check budget
- **WHEN** a provider cannot start within the probe count or time budget
- **THEN** it and all corresponding targets SHALL be `notChecked`; completed results SHALL still be returned

#### Scenario: Too many health requests
- **WHEN** the catalog already has a check running or the applicable admission budget is exhausted
- **THEN** the action SHALL return a fixed `429` with zero provider requests for that check

#### Scenario: Provider echoes a secret
- **WHEN** an upstream error or response with a malformed listing contains a secret in its text
- **THEN** neither that text nor the secret SHALL appear in any health response, log, metric or trace

### Requirement: List one saved provider's models
The `available-models` action SHALL accept exactly one `provider` query parameter naming a provider in the checked parent catalog and no body. It SHALL run the same stored-catalog preflight as selection and health before serving a listing, use only the named provider's saved key and validated destination, and never accept draft configuration or credentials. The action SHALL NOT run inference or modify the catalog.

#### Scenario: List one of two accounts of the same type
- **WHEN** a valid caller asks for one named provider in a saved catalog whose type supports listing
- **THEN** the action SHALL use that provider's account only and SHALL NOT substitute another provider's key or ambient credentials

#### Scenario: Browse before adding any models
- **WHEN** a valid caller asks for a provider with a supported listing in a saved catalog that has no configured models
- **THEN** the action SHALL list that provider's inventory using the usual listing rules

#### Scenario: Invalid input
- **WHEN** the action receives a body, a missing or invalid selector, duplicate selectors, or extra parameters
- **THEN** it SHALL return a fixed `400` with no provider request

#### Scenario: Unknown provider
- **WHEN** the selector is valid but absent from an otherwise valid catalog
- **THEN** the action SHALL return a fixed `404` with no provider request

#### Scenario: Invalid stored configuration
- **WHEN** the saved catalog fails shared shape, endpoint or key checks
- **THEN** the action SHALL return a fixed `424` without contacting the provider

### Requirement: Return bounded listing outcomes
An accepted listing request SHALL return `200` JSON with `status` and `modelIds`. Status SHALL be one of `ok`, `partial`, `invalidKey`, `unreachable`, `refused`, or `notChecked`. `modelIds` SHALL be a bounded, sorted array of distinct IDs from valid pages, with no upstream metadata. Direct IDs stay literal; Vertex IDs follow the shared resolver. `ok` and `partial` describe the listing only and SHALL NOT attest to inference. Other statuses SHALL return an empty array.

#### Scenario: Complete empty listing
- **WHEN** a provider returns a valid empty list and no further page is indicated
- **THEN** the action SHALL return `ok` with `modelIds: []`

#### Scenario: Incomplete listing
- **WHEN** at least one valid page is read but a later page fails, traversal reaches a bound before completion, or an ID cannot safely be returned
- **THEN** the action SHALL return `partial` with only the safe IDs observed

#### Scenario: Failure before any valid page
- **WHEN** the provider rejects the key, is unreachable, refuses the request, or cannot be checked within the response bound
- **THEN** the action SHALL use the same failure classifications as health for `status` without forwarding the upstream error

### Requirement: Bound and protect provider listing work
Inventory and health SHALL share endpoint validation and the bounded listing operation, with deadlines, response size and page limits, no redirects or request retries, and shared per-catalog and per-process admission for probes. The inventory route SHALL return fixed `429` on admission refusal. Gateway responses and telemetry SHALL NOT expose keys or serialize upstream URLs, cursors, headers, raw bodies or errors.

#### Scenario: Provider echoes the key in a successful listing
- **WHEN** a provider returns any saved key from the parent or its HTTP header wire form in an ID or continuation cursor
- **THEN** the ID SHALL NOT be returned, and the cursor SHALL NOT be followed
- **AND** the key SHALL NOT appear in logs, metrics or traces

### Requirement: Do not cache provider inventory
For a provider with a supported listing adapter, each admitted, valid request SHALL query the provider using the current checked parent. The Gateway SHALL NOT cache inventory, and Gateway-produced action responses SHALL use `Cache-Control: no-store`.

#### Scenario: A writer replaces a provider key
- **WHEN** an authorized and admitted listing request follows key replacement for a provider with a supported listing adapter
- **THEN** the action SHALL query the provider using the newly saved key rather than reuse the earlier listing

### Requirement: Qualified unlisted stack-catalog selectors
After listed lookup, selection SHALL split the selector at the first slash. For Vertex, the suffix SHALL contain a supported publisher and a bare model ID. Other providers use the literal suffix; Bedrock also checks saved target grammar and its exact block key. Selection SHALL apply the public-ID bounds, require opt-in, and exclude blocked targets, comparing resolved Vertex model IDs only within their publisher. It SHALL retain the full canonical ID and use only the selected instance's account without consulting inventory.

#### Scenario: Two instances of the same provider type are enabled
- **WHEN** a call requests `team-openai/org/new-model` and the catalog has enabled `team-openai` and `other-openai` instances but has no listed models
- **THEN** it SHALL select `org/new-model` with `team-openai`'s key only, with `team-openai/org/new-model` as the canonical ID
- **AND** requesting `org/new-model` without the instance qualifier SHALL fail as unknown if `org` is not an enabled instance

#### Scenario: Blocked, disabled or malformed unlisted selector
- **WHEN** there is no listed match and the request names a blocked ID, an instance that is unknown or off, or a missing or invalid suffix
- **THEN** the call SHALL fail with `404 model_not_found`, without building a candidate or contacting a provider

#### Scenario: Prefix or case differs from a blocked ID
- **WHEN** a valid unlisted selector's ID has a blocked ID as a proper prefix or differs only in case, with no exact resolved-ID match on Vertex
- **THEN** the blocklist SHALL NOT prevent selecting that ID

#### Scenario: Qualified Bedrock ARN, fallback and alias precedence
- **WHEN** a qualified-looking name is a listed ID or alias
- **THEN** listed resolution SHALL win
- **AND** otherwise an eligible qualified selector, including a valid ARN suffix with a slash, SHALL use the unchanged literal suffix and the selected saved account; a blocked fallback entry SHALL fail as unknown before invocation

#### Scenario: Qualified Vertex spelling resolves to a blocked backend
- **WHEN** an unlisted `team-vertex/anthropic/claude-sonnet-4-5` is requested and `team-vertex` blocks `anthropic/claude-sonnet-4-5@20250929`
- **THEN** selection SHALL return `404 model_not_found` before constructing a candidate or contacting Google
- **AND** a different Vertex version or another instance that is not blocked SHALL remain eligible under the existing rules

#### Scenario: Missing or unsupported publisher after listed lookup
- **WHEN** an unlisted Vertex selector uses an omitted, empty, or unsupported publisher
- **THEN** return `404 model_not_found` before constructing a candidate or contacting Google

#### Scenario: Listed ID or alias takes precedence over the Vertex grammar
- **WHEN** a listed ID or alias looks like a qualified Vertex selector but does not otherwise satisfy the unlisted grammar
- **THEN** select its configured target rather than treating it as an unlisted selector

#### Scenario: Listed and unlisted selectors use the same instance
- **WHEN** an authorized client selects a listed alias and then an eligible qualified Vertex selector for that same instance
- **THEN** both calls SHALL use that instance's saved credential and pass only the bare model ID to the selected publisher's native adapter

### Requirement: Blocklist applies to language-model routing
The provider blocklist SHALL apply to language-model routing. Provider-hosted tool options that name their own model SHALL NOT be covered.

#### Scenario: Hosted tool names a separate model
- **WHEN** an otherwise allowed language-model call sets a model ID in a provider-hosted tool option
- **THEN** that option SHALL follow the existing tool behavior, without a `modelBlocklist` check

### Requirement: No implicit fallback or policy grant for unlisted models
An unlisted selector SHALL resolve to one candidate and SHALL NOT inherit listed fallbacks or native option grants. An unlisted Anthropic candidate SHALL have no opt-in to container skills or server-side fallback. A caller MAY explicitly add fallback models using `gateway.models` under the usual catalog routing rules.

#### Scenario: Listed model targets the same backend
- **WHEN** an unlisted selector names the same backend ID as a differently named listed model with a fallback
- **THEN** selecting the unlisted ID alone SHALL compose exactly one candidate, without the listed fallback

#### Scenario: Explicit unlisted fallback
- **WHEN** a `gateway.models` entry is an eligible unlisted selector
- **THEN** routing SHALL include its single candidate subject to existing filtering, ordering and deduplication

#### Scenario: Blocked explicit fallback
- **WHEN** a `gateway.models` entry resolves to no listed model or alias and its qualified backend ID is blocked
- **THEN** the call SHALL fail with the existing unknown fallback-model error before constructing or invoking any candidate

#### Scenario: Anthropic opts in on an unlisted model
- **WHEN** a caller requests a container skill or active Anthropic server-side fallback on an unlisted candidate
- **THEN** the candidate SHALL refuse the option under the existing deny-by-default policy

### Requirement: Saved Vertex credentials belong to the call
A stack-catalog Vertex candidate SHALL use the shared inference path with only the selected instance's saved credential from the verified parent. The Gateway SHALL build the SDK service-account key from the typed fields and fixed `https://oauth2.googleapis.com/token` endpoint. It SHALL NOT use ADC, ambient quota, operator providers, or caller credentials. Models, keys and token sources SHALL NOT outlive the call, including SSE.

#### Scenario: Same names in concurrent calls
- **WHEN** two authorized calls select catalogs with the same provider name and model ID but different saved accounts, and an operator provider also uses those names
- **THEN** each call SHALL use only its own saved account and target

#### Scenario: Credential rotated while the previous token is valid
- **WHEN** Grafana passes a new saved credential and spec after an edit
- **THEN** the next call SHALL build from the new spec and credential, even when the old token is unexpired
- **AND** a previously authorized stream MAY finish on its old snapshot

### Requirement: Validate selected decrypted Vertex credentials
After authorized decryption, selection SHALL recheck the current spec and nonempty key set. It SHALL validate the local credential material for Vertex candidates retained by routing, before any provider request. A failed check SHALL yield the fixed catalog configuration error without parser, SDK or credential details.

#### Scenario: Required key or selected credential is unusable locally
- **WHEN** a decrypted key is missing or empty or a retained Vertex candidate's decrypted credential is malformed
- **THEN** selection SHALL fail with the fixed nonretryable catalog configuration error (`424`) with no token or inference request

#### Scenario: A candidate is filtered out
- **WHEN** an otherwise valid catalog has a Vertex candidate excluded by the routing controls
- **THEN** selection SHALL NOT build that candidate or try its credential

### Requirement: Vertex token exchange failures are safe upstream errors
Vertex token exchange SHALL be lazy, bounded and nonredirecting. A rejected exchange SHALL use the shared Vertex upstream error projection before capture, separate from local validation, caller permission and inference errors. Cancellation, timeouts, attempt eligibility and post-commit stream behavior SHALL retain existing Gateway semantics.

#### Scenario: Token rejected before inference
- **WHEN** Google rejects the saved account's token exchange
- **THEN** that attempt SHALL NOT send an inference request or leak credential fields, assertions, tokens, raw OAuth responses or URLs to public error evidence, plugin logs, metrics or observability
- **AND** a single-candidate rejection SHALL return the generic safe upstream error (`502`) rather than the local catalog configuration error (`424`)

#### Scenario: Native inference succeeds after token exchange
- **WHEN** an authorized catalog call presents a token from its saved account and Vertex succeeds
- **THEN** the response SHALL preserve the established inference output and attempt identity of the existing adapter and protocol

### Requirement: Explicit Vertex publisher listing health
An explicit health check SHALL validate and use only the checked parent's saved credential for each Vertex probe. It SHALL use one call-scoped token exchange at `https://oauth2.googleapis.com/token` with the cloud-platform scope and a first-page GET of `https://aiplatform.googleapis.com/v1beta1/publishers/anthropic/models` under one provider deadline.

#### Scenario: Writer checks a saved Vertex instance
- **WHEN** health probes a saved Vertex instance
- **THEN** it SHALL NOT follow redirects or page tokens, retry, use ambient credentials or an independently supplied quota project, invoke any model, or call a token-counting endpoint
- **AND** output and telemetry SHALL NOT expose credential fields, signed assertions, bearer tokens or upstream details

#### Scenario: Publisher listing succeeds
- **WHEN** Vertex returns a usable publisher listing page with the saved identity
- **THEN** the provider SHALL report `ok`, meaning only that the named identity read the publisher listing
- **AND** every corresponding primary and fallback SHALL report `notChecked`, whether the target appears, is missing, or more pages exist

#### Scenario: Google rejects or cannot serve the listing
- **WHEN** credential authentication is explicitly rejected, the publisher listing is refused or malformed, transport or an upstream server fails, or the check cannot complete within the listing bounds
- **THEN** the provider SHALL report the applicable existing `invalidKey`, `refused`, `unreachable` or `notChecked` status and every Vertex target SHALL report `notChecked`
- **AND** no outcome SHALL imply a decision about the project's ability to invoke a target

#### Scenario: OAuth HTTP 400 is not an explicit credential refusal
- **WHEN** Google's OAuth HTTP 400 body lacks the exact `error` member holding `invalid_grant` or `invalid_client`
- **THEN** the provider SHALL report `refused`, not `invalidKey`, without using `error_description`

#### Scenario: Budget interrupt or dependency failure
- **WHEN** the local context expires or is canceled during a probe, or a listing exceeds the response bound
- **THEN** the provider SHALL report `notChecked`
- **AND** unexpected transport or response-read failures with a live context and upstream 5xx responses SHALL report `unreachable`

#### Scenario: ProtoJSON omits an empty repeated field
- **WHEN** the first publisher page is a valid ProtoJSON object with no publisher rows
- **THEN** the provider SHALL report `ok` for the listing and SHALL NOT follow a cursor

#### Scenario: Unsupported providers do not count against the provider probe cap
- **WHEN** unsupported providers sort before providers with a listing adapter in an admitted health action
- **THEN** health SHALL count only supported providers against the provider probe cap and retain all unsupported providers and targets as `notChecked`

#### Scenario: Authorized writer requests Vertex inventory
- **WHEN** an authorized and admitted `available-models` request selects a saved Vertex provider
- **THEN** it SHALL use the named account to read a bounded live publisher listing, without consulting the latest health or discovery result

### Requirement: Vertex writer inventory uses observed Claude identifiers
The named writer inventory action SHALL use only the checked parent's saved credential and the same fixed token and publisher listing endpoints as health. It SHALL return only valid model IDs from observed Anthropic publisher rows, without a model allowlist or location filter. It SHALL NOT invoke a model, count tokens, or check project entitlement. The action SHALL NOT consult or populate the discovery cache.

#### Scenario: Saved provider serves listed models only
- **WHEN** a writer opens a saved Vertex picker without opting into unlisted serving
- **THEN** the named account's live listing SHALL still be available behind the existing writer permissions and listing limits

#### Scenario: Publisher inventory is incomplete
- **WHEN** a publisher row is malformed or cannot be safely returned, or traversal stops without exhausting available pages after a valid response
- **THEN** the writer inventory SHALL return `partial` with only the safe IDs observed within the budget
- **AND** it SHALL NOT use static examples or fabricate invocation versions

#### Scenario: Empty publisher page
- **WHEN** a valid response contains no rows and no continuation, and no prior rows or pages were omitted
- **THEN** inventory SHALL return `ok` and an empty array without implying that invocation is unavailable

#### Scenario: Publisher returns an unfamiliar model
- **WHEN** a usable Anthropic publisher row contains a valid model segment
- **THEN** writer inventory SHALL offer its ID even if the Gateway has no model or location mapping
- **AND** it SHALL use the shared Vertex ID resolver, canonicalizing known aliases and preserving other IDs literally
- **AND** the result SHALL NOT imply regional availability or project entitlement

#### Scenario: Saved Vertex admin action is refused by admission
- **WHEN** a health or available-models request cannot acquire its existing action admission slot, even if it would not probe any provider
- **THEN** it SHALL return the existing `429` document with no provider requests

### Requirement: Listed stack candidates enforce Anthropic policies
The Gateway SHALL recheck both policies on every use of the stored catalog. Each listed Anthropic candidate SHALL apply its own policies after translation and before unary or streaming native I/O, using only its instance's saved key and checked destination. Caller container IDs SHALL stay refused, and nothing SHALL change fallback ordering or expose policy values in discovery or refusals.

#### Scenario: Allowed and refused options
- **WHEN** an attempt receives skills or active server-side fallbacks
- **THEN** it SHALL send only options allowed by that candidate's corresponding policy; a missing policy or a disallowed option SHALL fail the attempt before native I/O under the existing fallback rules

#### Scenario: Invalid policy in a stored catalog
- **WHEN** a stored catalog fails the shared policy or blocklist checks
- **THEN** requests using the catalog SHALL fail with the fixed catalog configuration error without provider I/O or policy values in the response

#### Scenario: Unlisted selector shares a listed destination
- **WHEN** a synthesized `<instance>/<model>` selector reaches the same backend as a differently named listed route with grants
- **THEN** the synthesized candidate SHALL inherit neither policy and SHALL refuse skills and active server-side fallbacks

### Requirement: Saved Bedrock serves explicit catalog targets
The catalog's `language-model`, `v1/messages` and `v1/chat/completions` routes SHALL use signed regional Bedrock Converse for explicitly listed Bedrock targets. The usual routing controls, tool mappings, stream semantics and fallback limits SHALL apply. Bedrock SHALL also serve eligible qualified targets from opted-in saved instances. No Bedrock listing permission SHALL be needed for either selection.

#### Scenario: Same alias in different tenants
- **WHEN** two authorized requests in distinct tenants use the same catalog name, provider instance name and alias with different saved accounts
- **THEN** only each verified parent's provider account and region SHALL determine its outbound request, regardless of any matching operator alias or ambient AWS credentials

#### Scenario: Precommit fallback and postcommit failure
- **WHEN** a mapped tool call or tool-result request receives a fallback-eligible Bedrock failure before commitment
- **THEN** any subsequent attempt SHALL use the next eligible candidate of that same catalog with its own saved credential
- **AND** an attempt that commits streamed output or effects before failing SHALL NOT be replayed or trigger a later attempt

#### Scenario: AWS refuses the saved credential
- **WHEN** the configured AWS destination denies a shape-valid credential or it has expired
- **THEN** the attempt SHALL use the existing safe native failure path, and SHALL NOT switch identities except through an eligible explicit catalog fallback

#### Scenario: Manual target after failed listing
- **WHEN** Bedrock listing is denied, incomplete or exceeds a budget
- **THEN** a saved listed route or an otherwise eligible qualified selector SHALL still resolve without any listing call

### Requirement: Saved Bedrock attempt evidence is credential-safe
Saved Bedrock calls SHALL preserve the existing safe native failure and attempt projection. Responses, logs, traces, metrics and private evidence SHALL NOT contain the bundle, credential components or signing material. These calls SHALL NOT write private physical attempts.

#### Scenario: Upstream diagnostics echo the signature or component values
- **WHEN** a provider HTTP or stream failure contains credential or signing values, including supported escaped forms
- **THEN** no such values SHALL appear in failure evidence or projected metadata, while the existing safe status and retryability behavior is retained

#### Scenario: Supported native evidence
- **WHEN** a ProviderWire call to a saved Bedrock alias succeeds directly or after an eligible fallback
- **THEN** its overview SHALL distinguish requested alias, canonical route and actual candidates, and the result SHALL retain supported native metadata, usage and tool content

### Requirement: Signed Bedrock inventory uses only the verified parent
Bedrock inventory, explicit health and opted-in catalog discovery SHALL list the checked saved provider's account using that instance's source region and SigV4 bundle, including its session token when present. They SHALL NOT run inference, probe IAM/STS, use draft values, switch accounts or regions, follow redirects or retry failed requests. Save and admission SHALL NOT contact AWS.

#### Scenario: Exact native control-plane operations
- **WHEN** the checker probes a valid Bedrock instance
- **THEN** it SHALL sign bodyless HTTPS GETs to the fixed regional Bedrock control plane for `/foundation-models?byOutputModality=TEXT` and `/inference-profiles?maxResults=100`, using signing service `bedrock`
- **AND** any profile continuation SHALL pass its opaque token in one encoded `nextToken` query parameter; a foundation request SHALL NOT paginate

#### Scenario: Same provider name and overlapping catalog names
- **WHEN** two authorized tenants list identically named providers under their own checked catalogs
- **THEN** each request SHALL use only its own catalog instance's saved credential and endpoint, even if ambient AWS or operator credentials exist
- **AND** an unauthorized, unverified or invalid parent SHALL make no AWS request

### Requirement: Bound Bedrock inventory and return safe exact spellings
One Bedrock traversal SHALL share the existing provider and action budgets, limit foundation to one request and profiles to two pages, and retain only safe exact IDs or ARNs from the selected summary fields. Duplicate strings SHALL be returned once. Nested profile destinations, cursors, signing data and raw upstream diagnostics SHALL NOT appear in responses or telemetry.

#### Scenario: Authorized writer opens the Bedrock picker
- **WHEN** the named saved Bedrock provider is requested on `available-models`
- **THEN** one 30-second total traversal deadline SHALL cover both listing sources and all pages, subject to any earlier caller deadline or cancellation
- **AND** the existing 10-second response-header limit per upstream request, page and byte bounds, and shared admission limits SHALL still apply
- **AND** the Bedrock health and discovery budgets and other providers' inventory budgets SHALL remain unchanged

#### Scenario: Both sources finish or return empty arrays
- **WHEN** both sources exhaust their results with no omissions
- **THEN** inventory SHALL return `ok` and a sorted array of at most 512 distinct exact safely observed spellings, including `[]` for an empty result

#### Scenario: Invalid cursor, first-source denial or exhausted budget
- **WHEN** an accepted list has an unsafe or repeated continuation, one source fails or is omitted, or a budget prevents complete traversal
- **THEN** any safe IDs from accepted responses SHALL be preserved as `partial`; if no response was accepted, inventory SHALL return a fixed failure or `notChecked` with an empty array
- **AND** an unsafe or repeated cursor SHALL NOT be followed

#### Scenario: Claim-free listing projection
- **WHEN** a foundation row or system/application profile appears in any accepted list
- **THEN** its presence SHALL NOT claim Converse, streaming, tool, billing, quota or inference permission support

### Requirement: Bedrock health reports evidence for both sources
An explicit authorized Bedrock health check SHALL derive provider status from both scoped listing sources, and SHALL evaluate each configured primary and fallback by exact observed ID or ARN. Provider `ok` requires both sources to complete without omissions. No match or other result SHALL imply inference access or unavailability.

#### Scenario: Partial evidence
- **WHEN** at least one response was accepted but either source did not complete
- **THEN** the provider SHALL be `partial`, exact safe observations SHALL be `ok`, and unobserved targets SHALL be `notChecked`

#### Scenario: Both sources are complete
- **WHEN** both sources complete with no omissions
- **THEN** exact safe observations SHALL be `ok` and unobserved targets SHALL be `unknownModel` only in the sense of not listed in this inventory

#### Scenario: No accepted response
- **WHEN** neither source supplies an accepted response
- **THEN** the provider SHALL return the most specific fixed outcome in the order `invalidKey`, `refused`, `unreachable`, `notChecked`, and all targets SHALL be `notChecked`
- **AND** denial with HTTP 403 alone SHALL NOT be reported as `invalidKey`

#### Scenario: No configured targets
- **WHEN** an explicit health check includes an admitted Bedrock instance with no targets
- **THEN** the traversal SHALL attempt at most the first response from each source within budget, SHALL NOT follow a profile cursor, and SHALL report `partial` rather than `ok` if a further page is indicated
