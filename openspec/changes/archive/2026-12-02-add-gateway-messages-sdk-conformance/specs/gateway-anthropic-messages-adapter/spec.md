## ADDED Requirements

### Requirement: Mounted Messages SDK conformance

The Gateway conformance harness SHALL require deterministic mounted Messages
rows using pinned official Anthropic Go and Node clients. Each row SHALL check
the SDK outcome and the native request or non-invocation. Evidence SHALL identify
the execution host and distinguish capabilities applied, accepted but ignored,
or refused. These rows SHALL NOT constitute deployed Grafana, live provider,
or Claude Code evidence.

#### Scenario: Native text replay and credential separation

- **WHEN** a pinned client creates unary or streamed messages through the mounted namespaced route using bearer authentication and a model alias
- **THEN** it sees the canonical model, text, stop reason and usage and the native request uses the resolved model and a distinct backend credential
- **AND** matching-dialect text and usage are verified against immutable native replay

#### Scenario: Settings and refusals

- **WHEN** a request includes explicit parallel-tool settings or effort
- **THEN** the native request reflects the settings applied to that target and omits the ignored settings
- **AND** API-key-header-only authentication and unsupported content are verified as refusals without native invocation

#### Scenario: Tool continuation and stream termination

- **WHEN** the client consumes indexed interleaved tool blocks and continues with results for the returned tool IDs
- **THEN** the next native request carries those same call IDs and tool results
- **AND** a successful stream completes exactly once, while a stream that fails after output has an error and no successful terminal event
