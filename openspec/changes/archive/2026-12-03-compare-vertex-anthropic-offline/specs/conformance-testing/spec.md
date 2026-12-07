## ADDED Requirements

### Requirement: Offline Claude on Vertex differential

Required conformance tests SHALL run the public Go and pinned TypeScript Claude on Vertex constructors with no network inference or external credentials. The outbound capture SHALL preserve the SDKs' actual route construction and compare the HTTP method, regional origin, escaped path, query, auth mode without credential values, and complete JSON request. A reused Anthropic Messages response SHALL be identified as shared protocol input, not as a Vertex recording or proof of live acceptance.

#### Scenario: Unary and streaming managed requests
- **WHEN** each SDK replays unary and streaming Anthropic Messages input through its Vertex constructor
- **THEN** the differential verifies the distinct predict actions, the model in the path and not the body, Vertex version, messages and stream fields
- **AND** it compares meaningful unary output, ordered stream parts, finish reason and final usage

#### Scenario: Negative controls
- **WHEN** the captured target falls back to direct Anthropic or selects the wrong predict action, or one replay loses a stream delta or final usage
- **THEN** the same comparisons reject the corresponding route or output mismatch
