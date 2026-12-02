# Spec Delta

## ADDED Requirements

### Requirement: Regional operator Bedrock instances

The operator catalog SHALL accept named `type: bedrock` instances with an explicit `region` and listed Converse model IDs or inference profiles. Each instance SHALL use the deployment workload credential chain with SigV4 for the configured region and the regional Bedrock Runtime HTTPS endpoint. It MUST NOT accept `apiKeyEnv`, `baseURL`, or settings belonging to another provider type.

#### Scenario: Named targets retain their signing scopes
- **WHEN** two configured instances use different regions and one has an inference-profile ARN as its target
- **THEN** each attempted request SHALL use its configured regional authority and `bedrock` SigV4 scope with the exact configured model or profile encoded as one path segment
- **AND** conflicting ambient region, bearer and inference endpoint settings SHALL NOT change the account or destination

#### Scenario: Only local checks at startup
- **WHEN** the plugin initializes an operator catalog
- **THEN** a missing or malformed region, incompatible provider setting or invalid destination shape SHALL fail startup without exposing secret values or performing credential retrieval, endpoint probes or inference
- **AND** valid settings SHALL allow readiness without claiming that the credentials or target permit inference

#### Scenario: Existing key-based instances remain strict
- **WHEN** an existing key-based provider is configured without a required API-key reference or a resolved nonempty key
- **THEN** Bedrock's workload credential path SHALL NOT make that provider valid or available

### Requirement: Operator-only Bedrock account access

Bedrock workload credentials SHALL be available only to authorized invocations of listed operator-catalog routes. Discovery SHALL retain its existing authorized route and candidate projection without probing AWS or exposing credential sources or signing material. Bedrock SHALL NOT become available as a request BYOK provider, a saved catalog provider or an unlisted operator selector.

#### Scenario: Authenticated aliases discover and invoke configured Bedrock
- **WHEN** an authorized caller discovers then invokes a listed route by public ID or alias
- **THEN** discovery SHALL report configured candidate identity and order, while execution SHALL report only the established actual attempt evidence and preserve the supported native identity of the answer
- **AND** an unauthorized caller SHALL NOT discover or invoke the route

#### Scenario: Credential or selector cannot cross boundaries
- **WHEN** a caller uses request BYOK on a configured path, requests a Bedrock BYOK account, attempts to save Bedrock as a stack provider or invokes an unlisted Bedrock target
- **THEN** that selection SHALL fail before it can retrieve workload credentials or make a Bedrock call

### Requirement: Bedrock follows configured fallback and safe evidence

Bedrock SHALL participate in the existing ordered, bounded attempt rules as primary and fallback, with no narrowing of already-mapped requests to text. It SHALL preserve cancellation and MUST NOT replay after output or effects commit an attempt. Credential and signing material SHALL NOT appear in Gateway failure evidence, response headers or operator capture. Capture policy SHALL NOT change ordinary caller output.

#### Scenario: Mixed-provider route and commitment
- **WHEN** an eligible configured attempt fails before commitment
- **THEN** the next configured or authorized request-ordered candidate SHALL receive the supported mapped history, content and tools in its own representation
- **AND** when an attempt instead emits output or effects before failing, no later attempt SHALL begin

#### Scenario: Safe native failure evidence
- **WHEN** an ordinary unary or streaming native failure has supported diagnostics
- **THEN** it SHALL retain useful message, type, code, status and retryability in the existing summary positions, subject to existing bounds and redaction of actual credential and signing values
- **AND** a chain, signing or authentication failure SHALL NOT expose secret-bearing source details or introduce new request ID summary fields
- **AND** incomplete HTTP error bodies SHALL NOT supply native failure diagnostics, and stream diagnostic redaction SHALL NOT alter ordinary raw events
- **AND** enabling or disabling optional operator capture SHALL NOT change the caller's result or routing

### Requirement: Bedrock plugin host evidence

Automated tests SHALL use the real configured plugin path, dummy credentials and deterministic native responses to verify Bedrock over all three existing inference routes. Both the registered TypeScript Gateway client and the independent Go Grafana client SHALL exercise ProviderWire V4 unary and streaming calls. Synthetic Gateway evidence SHALL NOT be represented as imported provider conformance or a live recording.

#### Scenario: ProviderWire reasoning continuation through the plugin
- **WHEN** the first Bedrock response carries signed reasoning and the caller replays the returned reasoning in a second ProviderWire request
- **THEN** the native second request SHALL carry the original signed text and opaque signature as Bedrock reasoning content
- **AND** usage, warnings, finish information and supported native response identity and metadata SHALL use the established ProviderWire representation

#### Scenario: Unsupported custom tool result through the plugin
- **WHEN** the real Bedrock adapter receives valid ProviderWire history with a custom tool-result part it does not support on a Bedrock-only route
- **THEN** it SHALL refuse the part before native I/O and the Gateway SHALL return its fixed safe HTTP 400 without echoing caller content
