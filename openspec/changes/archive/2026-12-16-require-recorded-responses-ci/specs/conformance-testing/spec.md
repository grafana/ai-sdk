## RENAMED Requirements

- FROM: `### Requirement: Opt-in recorded Responses replay`
- TO: `### Requirement: Recorded Responses replay`

## MODIFIED Requirements

### Requirement: Recorded Responses replay

The conformance runner SHALL support explicitly selected current official Go and Node SDK replay of genuine native Responses events through the authenticated public Gateway namespace route. It SHALL report independently observed direct and mounted SDK evidence and native requests without modifying existing recordings or changing the default ProviderWire and inbound inventories. Normal candidate-source CI SHALL separately require the registered offline Responses inventory.

#### Scenario: Observe a supported mounted stream

- **WHEN** a recorded text, stateless tool continuation, or structured output row is selected
- **THEN** the runner SHALL check native method, path, request body, and credential separation
- **AND** it SHALL independently check SDK-observed interim deltas, ordered item/content lifecycle, identity correlation, terminal status, and usage
- **AND** a tool continuation SHALL use the preceding SDK-observed call and verify the corresponding native tool result

#### Scenario: Reject before native execution

- **WHEN** the runner probes the public route without authentication, with an authenticated non-POST method, or with disallowed storage
- **THEN** it SHALL confirm the corresponding 401, 405, or 400 refusal and no native request

#### Scenario: Require the registered Responses inventory on candidate source

- **WHEN** CI tests a pull request, a main push, or a merge-group candidate, except a pull request positively classified as documentation-only
- **THEN** the existing required Gateway conformance job SHALL separately run the registered recorded Responses inventory through a race-built platform test host and plugin with scoped loopback TLS trust
- **AND** it SHALL require the exact nonempty set of unique registered row IDs, successful direct and mounted SDK invocations, valid corresponding native requests, and zero native calls for the refusals
- **AND** it SHALL publish sanitized evidence attributable to the tested candidate, run and attempt, including row IDs, fixture digests, and per-leg evidence
- **AND** it SHALL NOT change the separately required packaged ProviderWire or recorded inbound Chat and Messages checks or give their plugin builds the Responses test trust

#### Scenario: Selected evidence cannot be skipped

- **WHEN** a selected row does not run, cannot consume or match the expected native inputs, or the run, evidence validation, publication, or cleanup fails
- **THEN** the required Responses check SHALL NOT pass
- **AND** when execution can publish diagnostics, they SHALL be bounded and shall not include raw SDK, native, or process output
