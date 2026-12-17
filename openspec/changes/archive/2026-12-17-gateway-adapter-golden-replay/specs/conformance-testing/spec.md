## ADDED Requirements

### Requirement: Gateway adapter mapping replay

Each committed provider-parts stream SHALL be consumed through the Gateway's Chat Completions, Anthropic Messages, OpenAI Responses and ProviderWire adapters without contacting a provider. The comparison SHALL use the provider parts as input and each client API's contract as the oracle, not snapshots of Gateway output. It SHALL cover text, client functions, terminal outcomes, represented usage and reasoning, and distinguish documented projection limits from unexpected differences.

#### Scenario: A supported provider stream crosses the adapter boundary

- **WHEN** a committed stream carries text, client function calls, usage, or reasoning
- **THEN** each official Chat Completions, Messages and Responses Go SDK SHALL consume the applicable stream and observe the values and terminal outcome specified for that API
- **AND** ProviderWire SHALL preserve the contracted stream parts and independently preserve the represented client request fields in the model call

#### Scenario: The target API cannot represent a provider part

- **WHEN** a stream carries a provider-only feature outside an adapter's supported subset
- **THEN** the adapter SHALL apply its documented projection or safe failure rather than returning that feature as an unrelated client operation
