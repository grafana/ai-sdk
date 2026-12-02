## ADDED Requirements

### Requirement: Qualified Vertex discovery requires observed and mapped inventory
Within existing discovery limits, discovery SHALL use the saved identity and fixed publisher endpoint to list Vertex only for opted-in instances with a documented model mapping for their location. Each qualified hint SHALL require an observed Anthropic publisher row or same-revision cached evidence and a documented mapping to an exact Claude invocation ID at the saved location. It SHALL use bounded pagination only as needed.

#### Scenario: Server observes an eligible model
- **WHEN** unlisted serving is enabled and an observed row maps unambiguously to a documented Claude ID for the saved location
- **THEN** catalog `config` SHALL publish the eligible qualified row with the existing wire schema and a description identifying it as a publisher hint whose project access was not checked

#### Scenario: Project data does not substantiate an exact ID
- **WHEN** no listing row is observed, a row or version is ambiguous, or the model is not documented for the saved location
- **THEN** discovery SHALL omit the unsubstantiated hint, retain the configured rows and not restrict manual invocation
- **AND** neither the generic publisher `versionId` nor a documented picker example without listing evidence SHALL produce a row

#### Scenario: Opt-out, shadow or blocklist
- **WHEN** unlisted serving is off, a configured ID or alias shadows the selector, or the instance blocks the literal or resolved model ID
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

## MODIFIED Requirements

### Requirement: Catalog provider discovery is bounded and best effort
Discovery SHALL list only opted-in providers with a supported listing adapter using the checked catalog's keys and the bounded provider listing transport. It SHALL admit at most one discovery per catalog and four per process, independently of health and provider inventory actions. It SHALL probe at most eight providers within two seconds and retain configured rows within the existing 1,024-ID budget including aliases. Inventory SHALL NOT be required for invocation.

#### Scenario: Listing is unavailable or incomplete
- **WHEN** a provider fails, returns a partial listing, or a discovery budget is exhausted
- **THEN** discovery SHALL still return all configured rows and any eligible IDs already collected within the budget, without upstream error details

#### Scenario: Inventory echoes a key
- **WHEN** an untrusted listing ID or continuation cursor contains a saved key, its header form, or a decoded credential field from any known Vertex account in the checked parent
- **THEN** discovery SHALL NOT publish the ID or follow that cursor
- **AND** protection SHALL be local to listing in that catalog, not a reason to contact any additional provider or cache credential material

#### Scenario: Discovery is busy
- **WHEN** another discovery for the catalog is active or the process-wide discovery slots are occupied
- **THEN** discovery SHALL return configured rows only
- **AND** discovery SHALL NOT occupy a health or provider inventory action slot

#### Scenario: Catalog includes Vertex without inventory
- **WHEN** an eligible Vertex mapping is unavailable or a Vertex probe has no usable listing
- **THEN** discovery SHALL preserve configured Vertex rows and listing for other providers
- **AND** if no mapping is available for the location it SHALL NOT probe that Vertex instance

#### Scenario: Future Vertex inventory contains an effectively blocked ID
- **WHEN** a qualifying publisher listing returns a row that maps to an effectively blocked ID
- **THEN** discovery SHALL omit the qualified row using the same blocklist checks as unlisted invocation
