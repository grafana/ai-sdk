## ADDED Requirements

### Requirement: Prompt extension fields retain opaque JSON values

Before any request transform, the provider SHALL forward `openaiCompatible` prompt extension values as opaque JSON, without decoding nested values or converting numbers to floating point. Forwarded extension members SHALL override same-name built-in members, except that generated thought-signature `extra_content` SHALL replace the extension's entire `extra_content` value.

#### Scenario: Raw numeric extension and tool-call collisions

- **WHEN** prompt extensions contain the nested integer `9007199254740993`, a tool-call `id`, and an extension `extra_content` alongside a typed thought signature
- **THEN** the native request SHALL preserve the integer, emit the extension's `id`, and use the generated tool-call `extra_content`.
