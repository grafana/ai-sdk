## MODIFIED Requirements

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
