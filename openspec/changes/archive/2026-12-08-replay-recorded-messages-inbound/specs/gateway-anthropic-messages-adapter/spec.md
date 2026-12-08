## ADDED Requirements

### Requirement: Mounted official Messages SDK evidence

The mounted SDK evidence SHALL use applicable native Anthropic recordings and
a pinned official SDK's direct replay as the reference. It SHALL NOT stand in
for focused handler or platform tests that cover refusals or failures.

#### Scenario: Namespaced Messages route and recorded tools

- **WHEN** the pinned Go and Node clients use a catalog alias and bearer token on the platform test host
- **THEN** the SDKs consume the mounted text and client-tool streams with the canonical model identity
- **AND** the native request resolves to the recorded model and preserves supported options and correlated tool results

#### Scenario: Evidence limits

- **WHEN** the corpus lacks a genuine input for a behavior or the profile does not exercise it
- **THEN** the result does not claim unary recordings, refusals, cancellation, post-output error timing, interleaved tool blocks, cross-provider mapping, deployed compatibility or real-agent support
