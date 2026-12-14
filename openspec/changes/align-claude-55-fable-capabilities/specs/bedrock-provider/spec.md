# Spec Delta

## MODIFIED Requirements

### Requirement: Converse Claude models that reject forced tool use

For Anthropic Bedrock IDs for Claude Sonnet 5.5, Opus 5.5, Fable 5.1 and Fable 5.2, required choice SHALL become auto; named choice SHALL become auto with only the named tool; each SHALL warn unsupported `toolChoice`. JSON schema responses SHALL use native output in `auto` when the schema is representable, and otherwise the system JSON instruction instead of the forced JSON tool, including in `jsonTool` mode.

#### Scenario: Required tool choice on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` is called with two function tools and tool choice `required`
- **THEN** `toolConfig.toolChoice` SHALL be `auto` and both tools SHALL be sent
- **AND** an unsupported `toolChoice` warning SHALL be emitted

#### Scenario: Named tool choice on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` is called with tools `weather` and `search` and tool choice `tool` named `search`
- **THEN** `toolConfig.toolChoice` SHALL be `auto` and only `search` SHALL be sent

#### Scenario: JSON response without native output on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` receives a JSON schema response with no caller tools and `structuredOutputMode` `jsonTool`
- **THEN** the JSON schema instruction SHALL be injected into the system prompt and no `json` tool or forced tool choice SHALL be sent

#### Scenario: JSON response on regional Opus 5.5 and Fable 5.1 or 5.2

- **WHEN** regional Claude Opus 5.5, Fable 5.1 or Fable 5.2 receives a representable JSON response schema in auto mode
- **THEN** Opus 5.5 SHALL use native output, and Fable 5.1 and Fable 5.2 SHALL use the system JSON instruction without a synthetic tool
- **AND** in jsonTool mode all three SHALL use the system JSON instruction

#### Scenario: between_tools effort limit

- **WHEN** provider options set `reasoningConfig: {type: "between_tools", maxReasoningEffort: "max"}` for `global.anthropic.claude-sonnet-5-5`
- **THEN** `additionalModelRequestFields.thinking` SHALL equal `{type: "between_tools"}` and `output_config.effort` SHALL equal `high`
- **AND** an unsupported warning for `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort` SHALL be emitted

#### Scenario: Claude Sonnet 5 keeps forced tool use

- **WHEN** `anthropic.claude-sonnet-5` is called with tool choice `required`
- **THEN** `toolConfig.toolChoice` SHALL be `any`

### Requirement: Converse adaptive effort mapping

When deriving adaptive effort without an explicit effort override, the provider SHALL send `low`, `medium`, `high`, and `max` as requested in `additionalModelRequestFields.output_config.effort`. It SHALL round `minimal` to `low` and `xhigh` to `high` unless the model supports `xhigh`. A level change SHALL emit a compatibility warning only when the mapped value supplies the effective effort.

#### Scenario: Converse adaptive extra-high effort mapping

- **WHEN** portable reasoning is `xhigh` without explicit effort on Claude Opus 4.7 or Claude Sonnet 4.6
- **THEN** Opus 4.7 SHALL receive `xhigh` without a warning, and Sonnet 4.6 SHALL receive `high` with a compatibility warning

#### Scenario: Fable 5.1, Fable 5.2 and Opus 5.5 retain the existing mapping

- **WHEN** portable reasoning is `xhigh` on Claude Fable 5.1, Fable 5.2 or Opus 5.5 without explicit effort
- **THEN** Converse SHALL send `xhigh` without a mapping warning

### Requirement: Converse disabled Anthropic thinking

Portable `none` and explicit disabled config SHALL send `thinking: {type: "disabled"}` when supported and omit the generated field on Claude 3.5 and earlier. Other models rejecting disabled thinking SHALL use `between_tools` if supported, otherwise `adaptive`. A substitution SHALL warn `unsupported` for explicit `providerOptions.amazonBedrock.reasoningConfig`, or `compatibility` for portable `reasoning`.

#### Scenario: Legacy Claude omits disabled thinking

- **WHEN** Claude 3.5 Sonnet is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** the request SHALL omit the generated thinking field without a reasoning warning

#### Scenario: Explicit disabled normalizes to the Sonnet 5.5 minimum

- **WHEN** root reasoning `none` accompanies explicit type `disabled` on Sonnet 5.5
- **THEN** the request SHALL send between-tools thinking with an unsupported warning and omit the budget and effort removed by custom portable reasoning

#### Scenario: Adaptive fallback from disabled thinking

- **WHEN** Claude Fable 5, Fable 5.1, Fable 5.2 or Opus 5.5, including regional or versioned Bedrock IDs, is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** the request SHALL use adaptive thinking
- **AND** for portable `none`, it SHALL preserve explicit provider effort or pass-through `output_config.effort` if present, preferring provider effort; otherwise it SHALL default to `low`
- **AND** for explicit disabled thinking, it SHALL NOT invent a default effort

#### Scenario: Fable 5.1, Fable 5.2 and Opus 5.5 retain disabled-field omission

- **WHEN** Claude Fable 5.1, Fable 5.2 or Opus 5.5 is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** Converse SHALL omit the disabled form and send adaptive thinking, with the effort precedence and warnings described above

#### Scenario: Incompatible effort is capped at high

- **WHEN** the effective effort is `xhigh` or `max` and thinking either becomes `between_tools` or remains disabled on a model that rejects disabled thinking above high effort
- **THEN** the provider SHALL lower the effort to `high` without dropping unrelated fields from `output_config`
- **AND** it SHALL warn `unsupported` with the feature path for the effective effort, either `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort` or `providerOptions.amazonBedrock.additionalModelRequestFields.output_config.effort`
