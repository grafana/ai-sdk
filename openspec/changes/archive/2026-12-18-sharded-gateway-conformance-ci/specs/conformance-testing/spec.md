## MODIFIED Requirements

### Requirement: Required gateway conformance for merging

The repository SHALL provide `mise run test-conformance-gateway` for manual replay. The required Gateway CI shards SHALL collectively run the full two-client provider matrix. The `conformance-test` status SHALL require both direct conformance and the required Gateway checks, including replay reconciliation. Gateway conformance SHALL NOT be a prerequisite of plugin package validation or retention.

#### Scenario: Run packaged replay shards
- **WHEN** CI runs the packaged matrix across shards
- **THEN** the shards SHALL use the same pinned Grafana image as the plugin end-to-end tests
- **AND** the direct job SHALL run independently and retain its own failing status

#### Scenario: Direct conformance passes and gateway conformance fails
- **WHEN** the required direct suite passes and gateway rows fail
- **THEN** the gateway check is visibly unsuccessful with its report available
- **AND** the required `conformance-test` status fails, blocking merging but not independently blocking plugin package validation

#### Scenario: Gateway failure is not disguised
- **WHEN** the gateway suite exits nonzero
- **THEN** CI SHALL publish available summaries and diagnostics, and the final status SHALL preserve the failure
- **AND** expected-failure annotations, ignored exit codes, and continue-on-error do not convert the check to success

#### Scenario: Direct regression remains blocking
- **WHEN** an existing direct conformance scenario regresses
- **THEN** the existing required check fails regardless of the gateway result

### Requirement: Required recorded Chat replay

CI SHALL verify the independent direct SDK expectations for the recorded Chat and Messages profiles and run the complete offline mounted inbound inventory across the replay shards on the candidate checkout. Its result SHALL contribute to required conformance without replacing the direct, ProviderWire, or standalone Chat checks.

#### Scenario: Required source candidates

- **WHEN** CI validates a source pull request, a merge group, or a push to the default branch
- **THEN** it checks every discovered recorded Chat and Messages expectation and runs every mounted inbound row exactly once across the shard matrix without external provider credentials
- **AND** missing or stale expectations, failed replay, or an absent report prevent required conformance from passing
- **AND** an incomplete selection does not satisfy the required check

#### Scenario: Narrative-only exemption

- **WHEN** the classifier confirms a narrative-only pull request
- **THEN** CI skips recorded inbound work
- **AND** failed or unknown classification does not bypass required replay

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
- **THEN** required conformance CI SHALL include the registered recorded Responses inventory in the replay shards, using a race-built platform test host and plugin with scoped loopback TLS trust isolated from the other replay groups
- **AND** it SHALL require the exact nonempty set of unique registered row IDs, successful direct and mounted SDK invocations, valid corresponding native requests, and zero native calls for the refusals
- **AND** it SHALL publish sanitized evidence attributable to the tested candidate, run and attempt, including row IDs, fixture digests, and per-leg evidence
- **AND** it SHALL NOT change the separately required packaged ProviderWire or recorded inbound Chat and Messages checks or give their plugin builds the Responses test trust

#### Scenario: Selected evidence cannot be skipped

- **WHEN** a selected row does not run, cannot consume or match the expected native inputs, or the run, evidence validation, publication, or cleanup fails
- **THEN** the required Responses check SHALL NOT pass
- **AND** when execution can publish diagnostics, they SHALL be bounded and shall not include raw SDK, native, or process output
