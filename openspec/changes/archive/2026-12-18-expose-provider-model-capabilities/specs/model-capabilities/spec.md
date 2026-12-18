# Model Capabilities Spec Delta

## ADDED Requirements

### Requirement: Public per-model catalog lookup

The Anthropic and OpenAI packages SHALL each expose a synchronous lookup by exact model ID. A match SHALL return the provider name, the queried model ID, and each endpoint's operation and typed public `OperationCapabilities`, matching the registered upstream provider lookup. Lookup SHALL require no model instance, credentials, or network access.

#### Scenario: Public Claude catalog entry

- **WHEN** a caller looks up `claude-sonnet-5-5` with the Anthropic provider
- **THEN** the result SHALL identify provider `anthropic`, preserve the input model ID, and expose `messages` with operation `language`

#### Scenario: OpenAI endpoint-specific declarations

- **WHEN** a caller looks up `gpt-6.3-astra` with the OpenAI provider
- **THEN** the result SHALL expose `responses` and `chat` with operation `language`
- **AND** `responses` SHALL declare audio and video input support, while `chat` SHALL declare both unsupported and omit `max` from its reasoning efforts

#### Scenario: Distinct endpoint and operation names

- **WHEN** a caller looks up `gpt-live-1` with the OpenAI provider
- **THEN** the result SHALL expose `live` with operation `realtime`, without adding a `realtime` endpoint

#### Scenario: Exact image alias

- **WHEN** a caller looks up `chatgpt-image-latest` with the OpenAI provider
- **THEN** the result SHALL preserve that alias as the model ID and expose the declared `image` capabilities

### Requirement: Unlisted catalog IDs

A model ID without a registered upstream public lookup result SHALL report not found. The lookup SHALL NOT infer a result from request-time family rules, deployment prefixes, snapshot suffixes, or a wildcard. Catalog membership SHALL NOT change what model IDs are accepted for requests.

#### Scenario: Runtime-known or custom IDs without public metadata

- **WHEN** a caller looks up `claude-opus-4-1` in Anthropic or `gpt-4o-mini-tts-2025-03-20` in OpenAI at the registered reference
- **THEN** the lookup SHALL report not found, even though upstream has private declarations for those IDs

#### Scenario: No wildcard or normalization

- **WHEN** a caller looks up an unlisted or case-altered ID, a transport-prefixed ID without a public alias, or the literal `*`
- **THEN** the lookup SHALL report not found, not a fallback catalog entry

### Requirement: Preserve capability support and omissions

Capability values SHALL distinguish supported, unsupported, unknown, and conditional support. Conditional support SHALL carry upstream's condition text as documentation, not an executable predicate. Missing fields SHALL remain distinguishable from explicit unsupported or unknown values.

#### Scenario: Conditional tool support

- **WHEN** a caller inspects computer use for `claude-sonnet-5-5` on `messages`
- **THEN** the lookup SHALL report conditional support with `Requires computer_toolset_20260801.`
- **AND** the same result SHALL report audio inputs as unsupported and the `taskBudget` option as unknown

#### Scenario: Endpoint-specific absence

- **WHEN** a caller inspects `gpt-6.3-astra` on `chat`
- **THEN** `configurationUpdates` and the `videoRead` tool capability SHALL be absent, not present with a false value

### Requirement: Endpoint provider-option metadata

Endpoints SHALL expose the exact upstream provider option names, descriptions, and model support where the public result declares options. An option with declared unknown support SHALL remain present; an endpoint without option metadata SHALL NOT synthesize any.

#### Scenario: Options appear only on the applicable endpoint

- **WHEN** a caller looks up `gpt-6.3-astra`
- **THEN** the `responses` endpoint SHALL declare `serviceTier` with description `Service tier for the request.` and condition `ultrafast is not supported.`
- **AND** the `chat` endpoint SHALL have no provider-option metadata

### Requirement: Catalog results are advisory and isolated

Public catalog lookup SHALL NOT apply request defaults or validate a request, imply live availability, or modify Gateway discovery. Changes a caller makes to a returned result SHALL NOT change subsequent lookup results.

#### Scenario: Mutating a returned result

- **WHEN** a caller edits a returned endpoint map, option, or reasoning-effort list
- **THEN** a later lookup for that model SHALL return the original catalog metadata
