## MODIFIED Requirements

### Requirement: Enrolled native inbound captures

The existing mounted inbound conformance job SHALL replay enrolled capture bundles without provider credentials or network access to providers, preserving their native response bytes and HTTP metadata.

#### Scenario: Replay independent evidence

- **WHEN** an enrolled case runs
- **THEN** matching native direct replay verifies the SDK observation; translated assertions use the genuine native response and the adapter's mapping rules, not an observation from the Gateway alone
- **AND** the mounted runner verifies eligible translated requests and proves the SDK consumes an event before each native stream completes
- **AND** a locally rejected request must not contact the backend; the declared error comparison verifies status, type and body shape with explicit intended differences

#### Scenario: Pin a named compatibility gap

- **WHEN** a replay includes a tracked compatibility gap
- **THEN** it must observe the specific linked deviation without accepting unrelated mismatches, and an unexpected pass fails the pin
- **AND** the report distinguishes the expected failure from passing compatibility evidence

#### Scenario: Replay direct OpenAI captures

- **WHEN** the suite replays Responses output limits or encrypted reasoning continuation
- **THEN** it verifies native requests, ordered output, terminal state and usage through the mounted route
- **AND** Chat captures without matching Responses provider bytes use direct replay plus a mounted request-only rejection check with no native calls; a matched positive request control may contact the replay backend

#### Scenario: Replay direct and mounted Vertex captures

- **WHEN** the suite replays an enrolled Vertex case
- **THEN** the direct Vertex SDK consumes preserved native responses and the mounted certified regional route uses the same replay transport
- **AND** OAuth is supplied by an offline stub; replay checks the synthetic bearer without using or recording a live OAuth exchange
- **AND** signed-thinking and cache gaps remain independently observable on Vertex, and translated tool loops use the genuine native observation as the reference
