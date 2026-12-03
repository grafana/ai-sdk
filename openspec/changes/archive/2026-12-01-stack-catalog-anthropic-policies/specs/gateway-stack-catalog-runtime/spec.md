## ADDED Requirements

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
