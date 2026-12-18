## MODIFIED Requirements

### Requirement: Documented Claude suggestions for a saved Vertex account
The saved Vertex picker SHALL call the existing writer listing action only when explicitly opened. It SHALL show only returned Claude IDs and explain outside the popup that suggestions do not verify project access. It SHALL allow manual entry on every outcome and SHALL NOT issue requests on typing, save, or page arrival.

#### Scenario: Picker has a documented ID at the saved location
- **WHEN** a permitted writer opens the Vertex picker
- **THEN** it SHALL show IDs only from the saved account's live listing, without interpreting the location as availability evidence
- **AND** when results contain usable IDs, the popup SHALL show the normal list even when the listing is partial, without publisher or incomplete-list warnings
- **AND** choosing a suggestion SHALL fill the field but neither save nor probe

#### Scenario: An ID or location has no evidence
- **WHEN** the listing returns no matching suggestion or the desired ID is absent
- **THEN** the writer SHALL still be able to type and save any ID passing the existing validation
