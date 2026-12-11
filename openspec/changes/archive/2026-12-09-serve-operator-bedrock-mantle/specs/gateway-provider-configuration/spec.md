## ADDED Requirements

### Requirement: Regional operator Bedrock Mantle instances

The operator model catalog SHALL accept named `type: bedrock-mantle` instances with only an explicit AWS `region`. Listed targets SHALL be bare vendor-qualified Mantle model IDs. The Gateway SHALL use the AWS workload credential chain and sign requests for the configured region with the `bedrock-mantle` service at the SDK-resolved regional Mantle HTTPS Responses endpoint.

#### Scenario: Startup is local and strict

- **WHEN** a Mantle catalog is loaded
- **THEN** startup SHALL NOT retrieve AWS credentials or invoke AWS
- **AND** a missing or invalid region, an unsupported field even if empty, or an invalid target SHALL fail startup without exposing secrets

#### Scenario: Conflicting ambient settings

- **WHEN** an authorized request selects an instance with a different region from ambient AWS settings, or an ambient Bedrock bearer token or base URL is present
- **THEN** the request SHALL use the configured region and SDK-resolved regional destination, sign with scope `<region>/bedrock-mantle/aws4_request`, and never use bearer authentication

### Requirement: Bedrock Mantle is limited to listed operator routes

Mantle SHALL be available only to authorized invocations of listed operator-catalog candidates. Discovery SHALL report configured candidate identities and aliases with routing slug `bedrock-mantle`, without contacting AWS or exposing credentials or endpoint configuration.

#### Scenario: A selector or credential source crosses boundaries

- **WHEN** a caller selects an unlisted Mantle target, sends request BYOK for Mantle or configures Mantle in a saved catalog
- **THEN** it SHALL NOT retrieve or use operator workload credentials

### Requirement: Mantle executes through the existing Responses translations

Mantle SHALL participate as a primary or fallback under existing Gateway ordering and commitment rules. Its actual attempt attribution SHALL be `bedrock-mantle.responses`. The Gateway SHALL use the bounded model transport and support unary and streaming calls through ProviderWire V4 and the existing OpenAI Chat Completions subset. The Anthropic Messages subset SHALL treat Mantle as an OpenAI Responses candidate under its existing approximation rules.

#### Scenario: A mixed route falls back to Mantle

- **WHEN** a non-Mantle primary returns a retryable failure before commitment and a listed Mantle fallback succeeds
- **THEN** the Gateway SHALL report the selected Mantle attempt without changing the public route ID

#### Scenario: Mantle reflects request signing material in diagnostics

- **WHEN** an upstream error or response identifier contains signing values from the current attempt
- **THEN** normalized and raw error evidence and the returned response identifiers SHALL NOT expose the signing values
- **AND** recognized AWS authentication failures SHALL use a fixed safe diagnostic

#### Scenario: Routing controls target Mantle

- **WHEN** a caller uses `bedrock-mantle` in `gateway.order` or `gateway.only`
- **THEN** the controls SHALL match the Mantle provider slug rather than its instance name or attempt attribution
