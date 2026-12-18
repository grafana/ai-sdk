# Spec Delta

## MODIFIED Requirements

### Requirement: Operator-only Bedrock account access

Bedrock workload credentials SHALL be available only to authorized invocations of listed operator-catalog routes. Discovery SHALL retain its existing authorized route and candidate projection without probing AWS or exposing credential sources or signing material. Request BYOK SHALL use only its own accounts under gateway-request-byok. Bedrock SHALL NOT become available as a saved catalog provider or an unlisted operator selector.

#### Scenario: Authenticated aliases discover and invoke configured Bedrock
- **WHEN** an authorized caller discovers then invokes a listed route by public ID or alias
- **THEN** discovery SHALL report configured candidate identity and order, while execution SHALL report only the established actual attempt evidence and preserve the supported native identity of the answer
- **AND** an unauthorized caller SHALL NOT discover or invoke the route

#### Scenario: Credential or selector cannot cross boundaries
- **WHEN** a caller uses request BYOK on a configured path, attempts to save Bedrock as a stack provider or invokes an unlisted Bedrock target
- **THEN** that selection SHALL fail before it can retrieve workload credentials or make a Bedrock call

#### Scenario: Bedrock BYOK is separate from operator settings
- **WHEN** an authorized Cloud BYOK caller requests the same native model as a configured operator route
- **THEN** the Gateway SHALL use only the request's eligible accounts and SHALL NOT retrieve workload credentials or consult the configured route
