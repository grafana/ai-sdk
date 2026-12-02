# Spec Delta

## MODIFIED Requirements

### Requirement: Stack catalog provider keys
Stack catalogs SHALL use each decrypted secure value, keyed by provider name, only for that catalog's candidates in the request that supplied it. Candidates SHALL use the shared model HTTP client and their type's native endpoint or a listed `baseURL` where supported. Operator providers, keys and endpoints, BYOK accounts and ambient SDK credentials SHALL NOT affect a stack-catalog call, and stack-catalog credentials SHALL NOT affect other calls.

#### Scenario: Stack catalog and operator catalog share a provider name
- **WHEN** the operator catalog's `anthropic` provider has a custom endpoint and key, and a stack catalog's `anthropic` provider has its own key
- **THEN** a stack-catalog call SHALL send the stack catalog's key to the native Anthropic endpoint, and an operator-catalog call SHALL keep using the operator key and endpoint

#### Scenario: Ambient credentials are present
- **WHEN** `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` or `OPENAI_BASE_URL` hold conflicting values
- **THEN** they SHALL NOT change the destination or authentication of a stack-catalog call

#### Scenario: Concurrent catalogs
- **WHEN** two requests for different stack catalogs with different keys for the same provider type run at once
- **THEN** each provider request SHALL carry only its own catalog's key

#### Scenario: Stack catalog with a listed endpoint
- **WHEN** a stack catalog's `openai-compatible` provider sets a listed `baseURL: https://llm.example.com/v1`
- **THEN** its key SHALL be sent only to that endpoint, through the shared model client

#### Scenario: Saved Bedrock provider sends only its stored signing credentials
- **WHEN** a listed saved target is invoked with a complete bundle, with or without a session token, and conflicting ambient AWS region, keys and Bedrock bearer token are available
- **THEN** the outbound Converse request SHALL use only the stored bundle, include a session token only if stored in that bundle, use the configured source region and `bedrock` signing scope, and encode the exact target as one path segment at the native regional Runtime endpoint

### Requirement: Operator-only Bedrock account access
Bedrock workload credentials SHALL be available only to authorized invocations of listed operator-catalog routes. Discovery SHALL retain its existing authorized route and candidate projection without probing AWS or exposing credential sources or signing material. This capability SHALL NOT enable request BYOK or unlisted operator Bedrock selectors. Saved catalog routes SHALL NOT access operator credentials.

#### Scenario: Authenticated aliases discover and invoke configured Bedrock
- **WHEN** an authorized caller discovers then invokes a listed route by public ID or alias
- **THEN** discovery SHALL report configured candidate identity and order, while execution SHALL report only the established actual attempt evidence and preserve the supported native identity of the answer
- **AND** an unauthorized caller SHALL NOT discover or invoke the route

#### Scenario: Credential or selector cannot cross boundaries
- **WHEN** a caller uses request BYOK on a configured path, attempts to invoke an unlisted operator Bedrock target, or a saved Bedrock catalog has a missing or invalid decrypted bundle
- **THEN** that selection SHALL fail before it can retrieve workload credentials or make a Bedrock call

#### Scenario: Saved credentials do not grant request-only access
- **WHEN** a request-only caller lacks an eligible Bedrock BYOK account and a saved Bedrock instance exists
- **THEN** the saved credential SHALL NOT make a BYOK selection valid

#### Scenario: Saved catalog credentials cannot affect the operator catalog
- **WHEN** a saved Bedrock instance shares a name with an operator Bedrock instance
- **THEN** an authorized listed operator invocation SHALL still use only the workload credential chain specified for that operator instance, never the saved bundle
