## MODIFIED Requirements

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
- **WHEN** a caller requests `config` for a catalog with a `serveAllModels` provider
- **THEN** discovery SHALL also list qualified selectors from that provider's saved account inventory, subject to eligibility and the discovery limits

#### Scenario: Inventory contains a blocked or shadowed selector
- **WHEN** an inventory ID is blocked for its provider, is invalid for unlisted invocation, or forms a qualified selector that violates the existing public-ID syntax or length bound or matches a listed ID or alias
- **THEN** discovery SHALL NOT add a row for that ID and SHALL preserve any listed route. The public-ID discovery check SHALL NOT restrict direct invocation

#### Scenario: Qualified row projection
- **WHEN** discovery adds a qualified selector
- **THEN** the row's ID and specification model ID SHALL be that selector, with one primary identifying the same provider instance, slug, and literal backend ID as invocation, and no aliases or fallbacks

#### Scenario: Bedrock inventory with a blocked or qualified-looking alias
- **WHEN** an opted-in provider returns a safe ID or ARN from a complete or partial inventory
- **THEN** discovery SHALL append it only if its literal qualified selector meets normal invocation policy, including the Bedrock block key, and does not shadow a listed ID or alias
- **AND** discovery SHALL NOT remove explicit rows on denial, exhaustion or cancellation of optional work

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
