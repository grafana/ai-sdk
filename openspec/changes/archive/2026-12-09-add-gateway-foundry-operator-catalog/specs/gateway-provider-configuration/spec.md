## ADDED Requirements

### Requirement: Listed operator Claude targets on Microsoft Foundry

The operator catalog SHALL accept named `type: azure-foundry` instances with an explicit HTTPS `baseURL` and `apiKeyEnv`. The endpoint SHALL be a Foundry resource host or its `/anthropic` root. Every primary or fallback target on the instance SHALL specify a bare canonical Claude `model` ID and a separate bare `deployment` name. Foundry instances SHALL NOT support Entra deployment identity, provider inventory, unlisted selectors, or the `skills` and `serverFallbacks` policies.

#### Scenario: Validate before readiness

- **WHEN** the Gateway loads a catalog with a missing or invalid endpoint, a missing or invalid credential reference or value, an invalid target, or an unsupported provider or target setting
- **THEN** startup SHALL fail with a safe error and without inference or an endpoint probe
- **AND** configuration shape errors SHALL fail before secret lookup

#### Scenario: Discover listed routes without using the key

- **WHEN** an authorized operator-catalog caller requests discovery
- **THEN** discovery SHALL report public IDs, aliases, configured candidate order, instance names, routing slug `azure`, and canonical Claude IDs without calling Foundry or publishing endpoints, credentials, or deployment names

#### Scenario: Credentials remain operator-only

- **WHEN** a caller uses request BYOK or selects a saved stack catalog
- **THEN** they SHALL NOT use the operator's Foundry instance, deployments, or credentials

### Requirement: Foundry follows configured execution and native Anthropic mapping

Foundry candidates SHALL use the shared Anthropic adapter and bounded model transport and SHALL participate in the existing configured execution path with ordered fallback and commitment. The routing slug SHALL be `azure`. Routing SHALL deduplicate Foundry destinations by instance and deployment name; distinct deployments of the same model SHALL remain independently selectable.

#### Scenario: Invoke the same catalog from each inference route

- **WHEN** an authorized operator-catalog caller selects a Foundry route by public ID or alias using ProviderWire V4, Anthropic Messages, or OpenAI Chat Completions in unary or streaming mode
- **THEN** the selected native request SHALL send the configured API key and the deployment name as its model
- **AND** normalized native identity in ProviderWire V4 and Chat Completions SHALL use the canonical Claude model ID, with provider `azure` where carried
- **AND** Anthropic Messages SHALL continue to report the canonical public catalog ID; no normalized identity SHALL use the deployment name

#### Scenario: Preserve native fallback metadata without attributing a Foundry hop

- **WHEN** Foundry returns an Anthropic fallback marker on a ProviderWire V4 call
- **THEN** the native custom content and optional raw stream events SHALL be preserved, but Gateway attribution SHALL NOT derive a served model ID from the marker
- **AND** the existing Messages and Chat Completions response subsets SHALL NOT be expanded

#### Scenario: Use Foundry as an alternative to another provider

- **WHEN** a configured non-Foundry primary fails before commitment and the Foundry candidate is next in the ordering
- **THEN** the Foundry candidate SHALL be attempted under the existing fallback rules
- **AND** output or provider effects that commit the primary SHALL prevent the later attempt
