## MODIFIED Requirements

### Requirement: The listing does not gate manual model entry
The **Add model** form SHALL accept IDs that are absent from the list, subject to the same validation as manual entry before listing was available. It SHALL show progress, an empty listing, and failure as distinct states without overwriting or disabling manual entry. It SHALL indicate incomplete results except when the Vertex picker has suggestions.

#### Scenario: Writer leaves search without confirming
- **WHEN** the writer presses Tab or Escape with a suggestion highlighted
- **THEN** the list SHALL close without replacing the typed model ID

#### Scenario: Listing is empty or fails
- **WHEN** the provider has no suggestions or a listing cannot be obtained
- **THEN** the picker SHALL show a fixed explanation, and the writer SHALL be able to add a custom ID

#### Scenario: Writer reopens the picker while the listing is pending
- **WHEN** the writer closes and reopens the picker before its request settles
- **THEN** the picker SHALL reuse that request and display its result; a successful catalog save SHALL invalidate pending requests for reuse

#### Scenario: Listing or health check is busy
- **WHEN** either action receives `429`
- **THEN** the page SHALL explain that another check is running and suggest trying again shortly

#### Scenario: Catalog changes while listing
- **WHEN** the catalog is saved or the writer closes the picker or leaves the catalog while a listing is in flight
- **THEN** the closed picker or superseded view SHALL NOT display the late result

### Requirement: Documented Claude suggestions for a saved Vertex account
The saved Vertex picker SHALL call the existing writer listing action only when explicitly opened. It SHALL show only returned Claude IDs and explain outside the popup that suggestions do not verify project access. It SHALL allow manual entry on every outcome and SHALL NOT issue requests on typing, save, or page arrival.

#### Scenario: Picker has a documented ID at the saved location
- **WHEN** a permitted writer opens the Vertex picker
- **THEN** it SHALL show applicable IDs only from the saved account's live listing
- **AND** when results contain usable IDs, the popup SHALL show the normal list even when the listing is partial, without publisher or incomplete-list warnings
- **AND** choosing a suggestion SHALL fill the field but neither save nor probe

#### Scenario: An ID or location has no evidence
- **WHEN** the listing returns no matching suggestion for the location or the desired ID is absent
- **THEN** the writer SHALL still be able to type and save any ID passing the existing validation
