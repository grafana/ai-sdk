## MODIFIED Requirements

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
- **THEN** it SHALL use the named account to read a bounded live publisher listing, without consulting the latest health or discovery result

## ADDED Requirements

### Requirement: Vertex writer inventory uses observed Claude identifiers
The named writer inventory action SHALL use only the checked parent's saved credential and the same fixed token and publisher listing endpoints as health. It SHALL return only observed publisher rows that map to documented bare Claude IDs for the saved location. It SHALL NOT invoke a model, count tokens, or check project entitlement. The action SHALL NOT consult or populate the discovery cache.

#### Scenario: Saved provider serves listed models only
- **WHEN** a writer opens a saved Vertex picker without opting into unlisted serving
- **THEN** the named account's live listing SHALL still be available behind the existing writer permissions and listing limits

#### Scenario: Publisher inventory is incomplete
- **WHEN** a publisher row cannot be mapped, safely returned or verified for the location, or traversal stops without exhausting available pages after a valid response
- **THEN** the writer inventory SHALL return `partial` with only the safe bare IDs observed within the budget
- **AND** it SHALL NOT use static examples or fabricate invocation versions

#### Scenario: Empty publisher page
- **WHEN** a valid response contains no rows and no continuation, and no prior rows or pages were omitted
- **THEN** inventory SHALL return `ok` and an empty array without implying that invocation is unavailable
