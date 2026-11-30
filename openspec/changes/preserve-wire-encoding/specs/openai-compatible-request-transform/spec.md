## ADDED Requirements

### Requirement: Prompt extension fields retain opaque JSON values

Before applying a request transform, the provider SHALL emit `openaiCompatible` prompt extension values without converting JSON numbers to floating point. A prompt extension member SHALL override a same-name built-in member at its message, content-part, or tool-call location. The generated tool-call `extra_content` carrying a thought signature SHALL override the extension's entire `extra_content` value when present.

#### Scenario: Raw numeric extension and tool-call collisions

- **WHEN** prompt extensions contain the nested integer `9007199254740993`, a tool-call `id`, and an extension `extra_content` alongside a typed thought signature
- **THEN** the native request SHALL preserve the integer, emit the extension's `id`, and use the generated tool-call `extra_content`.
