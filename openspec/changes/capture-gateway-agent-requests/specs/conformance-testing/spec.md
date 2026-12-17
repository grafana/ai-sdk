## ADDED Requirements

### Requirement: Capture real coding-agent exchanges locally

The Gateway conformance tooling SHALL support attended local capture from
pinned official coding agents through isolated capture listeners. Only an
approved native forwarder may hold a real credential. The tooling SHALL
record the observed client request and native response bytes and allowlisted
HTTP metadata after screening, with the agent version and verified binary
digest. It SHALL NOT inject optional inference settings to make an observed
request fit a fixture schema.

#### Scenario: Agent sends a tool loop and an uncapped title request

- **WHEN** an approved confined agent sends a tool request, continuation, and
  a separate title request that omits its output token limit
- **THEN** the capture records all three admitted exchanges in request order
- **AND** the title request still has no token limit, and its metadata records
  that no cap was sent
- **AND** the CLI never receives the real provider credential

#### Scenario: Capture does not pass its recording boundary

- **WHEN** an unapproved route, sensitive content, incomplete exchange, or
  mismatched approval is observed
- **THEN** the capture does not publish a replay bundle

### Requirement: Replay enrolled agent requests offline

The inbound conformance suite SHALL replay enrolled agent HTTP exchanges
through mounted Gateway catalog routes without live provider calls or agent
processes. It SHALL use captured native responses for the matching backend
dialect and distinguish observed compatibility from known incompatibilities.

#### Scenario: Agent replay matches its native reference

- **WHEN** a recorded request is admitted and its replay output and native
  request match the reference after documented adaptations
- **THEN** the regression check passes for that exchange

#### Scenario: Agent replay exercises a named compatibility gap

- **WHEN** a replay is enrolled with known differences and owning issues
- **THEN** the exact known differences are reported separately from native
  parity
- **AND** missing or changed differences, setup errors, and unintended
  unconsumed or extra native requests fail the check rather than being suppressed
- **AND** a known pre-native refusal is verified against the protocol error and
  a separate admission control that reaches the backend
