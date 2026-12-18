## ADDED Requirements

### Requirement: Long-running inference operations
The Gateway app manifest SHALL declare the Boolean extension `x-grafana-long-running: true` on exactly the POST operations for `/language-model`, `/v1/chat/completions`, and `/v1/messages` at both namespace scope and under `/modelcatalogs/{name}`. Other operations SHALL omit the extension. Paths and permissions SHALL remain unchanged.

#### Scenario: Supported Grafana serves long-running inference
- **WHEN** Grafana 13.4 or later serves a marked operation
- **THEN** Grafana SHALL omit its 60-second route timeout for unary and streaming requests, while the Gateway's inference budget and any shorter incoming deadline still apply
- **AND** unmarked operations SHALL retain their existing host policy

#### Scenario: Older Grafana ignores the extension
- **WHEN** an older Grafana version that can serve the Gateway routes receives a marked request
- **THEN** it SHALL still apply its 60-second route timeout

#### Scenario: Test host models the operation opt-out
- **WHEN** tests enable manifest-driven deadline selection together with the test host's route deadline
- **THEN** the host SHALL skip adding that deadline only for operations marked with Boolean true in the generated manifest
- **AND** command tests SHALL observe a marked stream's terminal event beyond the simulated deadline and an unmarked operation canceled by it
- **AND** the test host SHALL still support applying the configured deadline to all forwarded routes without the opt-in

#### Scenario: Verify Grafana behavior separately
- **WHEN** the compatibility claim is validated on a real host
- **THEN** the smoke test SHALL use tagged Grafana 13.4.0 or later and verify that a marked stream beyond 60 seconds reaches its terminal event while a bounded operation retains the host deadline
- **AND** the test host SHALL NOT be cited as proof of Grafana deadline handling or restart behavior

#### Scenario: Deployment guidance describes interruption
- **WHEN** operator documentation describes long-running requests
- **THEN** it SHALL explain that a Grafana or proxy restart can still interrupt an in-progress request
