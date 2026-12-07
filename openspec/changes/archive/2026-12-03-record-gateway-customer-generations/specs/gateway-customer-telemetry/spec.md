## ADDED Requirements

### Requirement: Customer recording on shared inference routes

The Gateway SHALL acquire authorized customer signal bindings only for request BYOK and stack catalog selections, using the verified caller on the shared logical model path. The first call after successful cold resolution SHALL be observed. The configured producer SHALL use the generation middleware with an isolated metadata-only client, an independently sampled customer trace and independently authorized model metrics.

#### Scenario: Unary or completed stream
- **WHEN** an eligible customer makes a supported model request
- **THEN** one canonical generation span carries request-scoped correlation, normalized usage and completion state
- **AND** streaming uses the final reported response usage and releases each lease exactly once after observation, including EOF, cancellation and failure

#### Scenario: Configured accounts on a customer stack
- **WHEN** a unary or streaming call uses configured operator accounts, including on a stack with active customer exporters
- **THEN** the Gateway SHALL skip customer settings lookup and customer signal recording while preserving inference and operator observation

#### Scenario: Isolated execution and delivery
- **WHEN** a customer signal is disabled, unavailable or its exporter fails
- **THEN** inference and operator recording retain their own context, credentials and result
- **AND** no fallback destination receives the signal

#### Scenario: Metadata-only capture
- **WHEN** a native request, response or error includes content, credentials or arbitrary metadata
- **THEN** customer signals contain only the reviewed generation fields and metric dimensions
