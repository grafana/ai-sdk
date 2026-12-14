## ADDED Requirements

### Requirement: Opt-in recorded Responses replay

The conformance runner SHALL support explicitly selected current official Go and Node SDK replay of genuine native Responses events through the authenticated public Gateway route. It SHALL report independently observed direct and mounted SDK evidence and native requests without modifying existing recordings or changing the default ProviderWire and inbound inventories.

#### Scenario: Observe a supported mounted stream

- **WHEN** a recorded text, stateless tool continuation, or structured output row is selected
- **THEN** the runner SHALL check native method, path, request body, and credential separation
- **AND** it SHALL independently check SDK-observed interim deltas, ordered item/content lifecycle, identity correlation, terminal status, and usage
- **AND** a tool continuation SHALL use the preceding SDK-observed call and verify the corresponding native tool result

#### Scenario: Reject before native execution

- **WHEN** the runner probes the public route without valid authentication or with a non-POST method
- **THEN** it SHALL confirm the refusal and no native request

#### Scenario: Selected evidence cannot be skipped

- **WHEN** a selected row cannot run, consume the expected native inputs, or match the contract
- **THEN** it SHALL NOT count as passed
