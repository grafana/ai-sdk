## ADDED Requirements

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

#### Scenario: Unsupported providers do not consume probe slots
- **WHEN** unsupported providers sort before providers with a listing adapter
- **THEN** health SHALL count only supported providers against the provider probe cap and retain all unsupported providers and targets as `notChecked`

#### Scenario: Authorized writer requests Vertex inventory
- **WHEN** `available-models` selects a saved Vertex provider
- **THEN** it SHALL return `notChecked` and an empty `modelIds` array without Vertex requests, regardless of the latest health or discovery result

## MODIFIED Requirements

### Requirement: Health checks use provider model listings
The action SHALL use read-only provider model listings, not inference. A valid listing response SHALL confirm that the listing request was accepted, and only an exact match on the configured backend model ID SHALL count as listed for providers whose listings report backend model IDs. A Vertex publisher listing SHALL NOT establish target statuses. A match SHALL NOT attest to inference, quota, billing, or capability support.

#### Scenario: Catalog has primary and fallback models
- **WHEN** a catalog has primary and fallback targets sharing a provider
- **THEN** both SHALL be evaluated independently using the same listing traversal for that provider, not a call per model

### Requirement: Closed health results for the saved catalog
On an accepted check the response SHALL be non-cacheable `200` JSON with `providers` mapping provider names to statuses, and `models` mapping canonical model IDs to a `primary` status and ordered `fallback` statuses. Statuses SHALL use only `ok`, `invalidKey`, `unknownModel`, `unreachable`, `refused`, and `notChecked`. Aliases SHALL NOT produce separate model entries.

#### Scenario: Catalog without providers
- **WHEN** a health check targets a stored catalog that has no providers
- **THEN** it SHALL return the fixed catalog configuration error (`424`) without contacting any provider

#### Scenario: Provider with no configured targets
- **WHEN** a health check probes a connected provider that is neither a primary nor a fallback of any configured model
- **THEN** it SHALL check the first listing page with the same provider outcomes as other providers, SHALL NOT request another page, and SHALL NOT emit any target statuses for that provider

#### Scenario: Accepted native listing
- **WHEN** the official endpoint other than the Vertex publisher listing returns a valid model listing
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
- **WHEN** listing fails after at least one valid page
- **THEN** the provider and the already observed targets SHALL remain `ok` and unobserved targets SHALL be `notChecked`

### Requirement: Do not cache provider inventory
Each admitted, valid request for a provider with supported writer inventory SHALL query the provider using the current checked parent. The Gateway SHALL NOT cache inventory, and Gateway-produced action responses SHALL use `Cache-Control: no-store`.

#### Scenario: A writer replaces a provider key
- **WHEN** an authorized caller requests a listing after key replacement
- **THEN** the action SHALL query the provider using the newly saved key rather than reuse the earlier listing

## REMOVED Requirements

### Requirement: No Vertex listing probe until inventory is supported
**Reason**: The saved Vertex account can now check publisher listing readability and contribute bounded discovery hints.
**Migration**: Vertex writer inventory stays unchecked. Explicit health uses the new first-page listing behavior.
