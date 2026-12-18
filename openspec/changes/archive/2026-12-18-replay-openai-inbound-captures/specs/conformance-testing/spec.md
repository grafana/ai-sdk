## MODIFIED Requirements

### Requirement: Incremental mounted inbound replay

Mounted Chat Completions and Messages streaming exchanges SHALL replay complete SSE events in order, preserving the provider input. Replay SHALL hold the response open after the first event until the official client SDK consumes a stream event. A streaming exchange without that evidence SHALL fail within a bounded deadline. Unary responses SHALL NOT wait for a stream event.

#### Scenario: Incremental tool continuation
- **WHEN** a recorded client-tool case makes multiple streaming exchanges
- **THEN** the SDK receives an event while each corresponding native response is still held open, including each continuation
- **AND** replay still enforces native request matching and rejects extra or stray requests and unconsumed responses

#### Scenario: A client receives no incremental output
- **WHEN** the Gateway or another transport layer buffers the whole response
- **THEN** replay fails the streaming check rather than releasing the remaining events and accepting the final SDK result



#### Scenario: Mounted OpenAI Responses startup
- **WHEN** an OpenAI Responses capture replays through the mounted Gateway
- **THEN** replay releases `response.created` and `response.in_progress` to satisfy the native provider's startup preflight, then holds before the first output event until the official client consumes an event
- **AND** failure to observe incremental delivery fails the replay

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
