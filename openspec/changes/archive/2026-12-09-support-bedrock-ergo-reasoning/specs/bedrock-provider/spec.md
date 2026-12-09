## ADDED Requirements

### Requirement: Converse Amazon Ergo effort routing

For non-Anthropic model IDs containing `amazon.ergo-1.0`, the provider SHALL send resolved effort under `additionalModelRequestFields.reasoning.effort`, preserving unrelated reasoning fields. Portable `none` and `minimal` SHALL map to `low` with a compatibility warning; `low`, `medium`, `high`, `xhigh` and `max` SHALL remain unchanged. Explicit reasoning configuration SHALL retain the existing precedence rules.

#### Scenario: Registered and profile Ergo IDs

- **WHEN** `us.amazon.ergo-1.0`, `global.amazon.ergo-1.0` or an inference-profile ARN containing `amazon.ergo-1.0` receives portable effort from low through max
- **THEN** the request SHALL send that effort nested under `reasoning`, preserving `reasoning.summary`
- **AND** neither `reasoning_effort` nor `reasoningConfig` SHALL be introduced

#### Scenario: Ergo cannot disable portable reasoning

- **WHEN** Ergo receives portable `none` or `minimal` without an explicit effort override
- **THEN** it SHALL send `reasoning.effort: low` and one compatibility warning for `reasoning` with details `reasoning "none" is not directly supported by this model. mapped to effort "low".` or the corresponding `minimal` text

#### Scenario: Explicit configuration and absent reasoning

- **WHEN** Ergo receives explicit `reasoningConfig.maxReasoningEffort` together with portable reasoning
- **THEN** the explicit effort SHALL win without a derived compatibility warning
- **AND** explicitly disabled configuration with portable reasoning SHALL omit derived effort

#### Scenario: No requested effort

- **WHEN** Ergo has no reasoning setting or uses provider-default reasoning without an explicit effort
- **THEN** no effort field SHALL be introduced

#### Scenario: Advisory catalog

- **WHEN** the caller lists Bedrock model IDs
- **THEN** the advisory list SHALL include `us.amazon.ergo-1.0` and `global.amazon.ergo-1.0`

### Requirement: Converse rejected-setting warning text

Ergo SHALL omit temperature, topP and stop sequences. Every setting rejected by the model-specific Converse setting policy, including existing OpenAI rejections, SHALL produce an unsupported warning for that feature with details `<feature> is not supported by this model on the Converse API`.

#### Scenario: Ergo request settings

- **WHEN** Ergo receives temperature, topP, stop sequences, max output tokens and topK
- **THEN** the first three SHALL be omitted with exact rejection warnings while max tokens and topK remain

#### Scenario: Other model behavior

- **WHEN** Nova receives ordinary supported sampling settings or an OpenAI model receives a setting it rejects
- **THEN** Nova SHALL keep those settings and OpenAI SHALL retain its existing omission policy with the corrected common warning text
