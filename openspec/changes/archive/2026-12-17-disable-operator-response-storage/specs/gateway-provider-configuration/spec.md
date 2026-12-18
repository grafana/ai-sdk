## MODIFIED Requirements

### Requirement: OpenAI Responses provider configuration
The Gateway SHALL support `providers.<name>` instances with `type: openai`, a non-empty `apiKeyEnv`, and an optional `baseURL` (default `https://api.openai.com/v1`). A non-empty `baseURL` SHALL pass credential-free endpoint validation and use HTTPS in all modes. The Gateway SHALL send `store: false` on operator-configured OpenAI and Bedrock Mantle Responses attempts across all inbound adapters.

#### Scenario: Configured Responses request does not enable storage
- **WHEN** a unary or streaming call using operator-configured access reaches an OpenAI or Bedrock Mantle Responses model with `store` omitted or set to `false`, directly or as a fallback
- **THEN** the outgoing provider request SHALL explicitly contain `store: false`
- **AND** reasoning models SHALL request `reasoning.encrypted_content` for stateless continuation
- **AND** Responses conversion SHALL apply its stateless history rules, sending eligible history inline rather than referring to stored items.

#### Scenario: ProviderWire caller explicitly enables storage
- **WHEN** a ProviderWire caller sets `providerOptions.openai.store: true`
- **THEN** configured-account access SHALL reject the request before provider I/O with `400` and `param: "store"`
- **AND** BYOK and saved stack catalog access SHALL keep forwarding the caller's option to OpenAI unchanged.

#### Scenario: Standalone provider calls
- **WHEN** an application calls the OpenAI or Bedrock Mantle provider directly through the SDK rather than through the Gateway
- **THEN** the Gateway's storage policy SHALL NOT apply.

#### Scenario: Inbound adapter is stateless
- **WHEN** a caller uses the OpenAI-compatible `/v1/responses` adapter
- **THEN** the adapter SHALL continue to require explicit `store: false` for every credential source because it supports stateless continuation, not replay by reference
- **AND** Chat Completions SHALL continue to refuse `store: true`
- **AND** Anthropic Messages SHALL continue to expose no `store` field and translate OpenAI Responses calls to `store: false` for every supported credential source, including saved stack catalogs. This is an adapter rule, not an extension of the operator storage policy.

#### Scenario: OpenAI provider without a base URL
- **WHEN** a `type: openai` provider sets `apiKeyEnv` but no `baseURL`
- **THEN** configuration SHALL load
- **AND** its models SHALL send requests to `https://api.openai.com/v1/responses`

#### Scenario: Plaintext native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets an `http://` base URL, including a loopback URL or an entry in `custom_endpoints`
- **THEN** the Gateway SHALL fail startup before readiness or provider I/O
- **AND** the error SHALL identify `providers.<name>.baseURL` and the HTTPS requirement without echoing the URL or credentials

#### Scenario: Custom HTTPS native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets a valid HTTPS base URL not in `custom_endpoints`
- **THEN** startup SHALL accept the endpoint and runtime SHALL use the shared model client to reach it without consulting the list
