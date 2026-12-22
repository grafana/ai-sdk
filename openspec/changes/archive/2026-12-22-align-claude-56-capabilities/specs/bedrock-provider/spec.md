## MODIFIED Requirements

### Requirement: Native structured output for supported Anthropic models

For JSON schemas, the provider SHALL select native output, a JSON tool or a JSON instruction by effective `structuredOutputMode`. `auto` SHALL use native output only for representable schemas on Anthropic models with reliable native support (strict-tool allowlist minus Sonnet 4.6/Haiku 4.5) and capability, thinking, or Anthropic family; `outputFormat` bypasses it. Outside `jsonTool`, unknown Claude IDs, and models lacking strict tools with caller tools, SHALL use the JSON instruction.

#### Scenario: Native JSON output on supported Anthropic model

- **WHEN** the model supports structured output and `ResponseFormat.Type = json` with a schema
- **THEN** the request body includes `additionalModelRequestFields.output_config.format = {type: "json_schema", schema: <sanitized schema>}` and no synthetic `json` tool

#### Scenario: Native output retains root reference definitions

- **WHEN** a native response schema has a root `$ref` alongside `definitions` or `$defs`
- **THEN** `output_config.format.schema` SHALL keep the reference and recursively sanitize each sibling definition map
- **AND** it SHALL drop all other sibling keywords

#### Scenario: JSON-tool fallback on unsupported model

- **WHEN** a non-Claude model, or a Claude model not routed to the JSON instruction, does not use native structured output, there are no caller tools, and `ResponseFormat.Type = json` with a schema
- **THEN** the provider injects a synthetic tool named `json` with the schema as inputSchema, sets `toolChoice = required`, and translates the tool call into the final text in the response

#### Scenario: Opus 4.7/4.8 structured output with user tools

- **WHEN** Claude Opus 4.7 or 4.8 receives a JSON response schema, at least one user tool, and `auto` mode
- **THEN** the provider keeps the user tools selectable, omits `output_config.format`, and injects the JSON schema instruction into the system prompt

#### Scenario: Unknown Claude structured output uses instruction

- **WHEN** an unknown, future major, or future minor Claude ID (including regional prefixes and explicit Anthropic family) receives a JSON response schema in `auto` mode, with or without thinking or user tools
- **THEN** `output_config.format` is absent, no synthetic `json` tool or forced tool choice is sent, the JSON schema instruction is injected into the system prompt, and caller messages are unchanged
- **AND** a Claude ID is unknown here when it lacks reliable native support and is not a known model with structured-output capability

#### Scenario: Known Claude outside native auto routing keeps JSON tool

- **WHEN** a legacy Claude model receives a JSON response schema in `auto` mode without user tools
- **THEN** the synthetic `json` tool and required choice are emitted; legacy Claude with thinking uses native output

#### Scenario: Claude 5 native output

- **WHEN** Opus 5, Opus 5.5, Opus 5.6, Sonnet 5, Sonnet 5.5, Sonnet 5.6 or Haiku 5.5 receives a representable JSON response schema in `auto` mode, with or without thinking or user tools
- **THEN** `output_config.format` contains the sanitized schema, no synthetic `json` tool is sent, and caller tools are unchanged

#### Scenario: Unrepresentable schema falls back

- **WHEN** a model that would use native output in `auto` receives an open-object, self-referencing, or more-than-ten-optional-property schema
- **THEN** `output_config.format` is absent; a model that accepts forced tool use receives the synthetic `json` tool with required choice, and a model that rejects it receives the JSON schema instruction

### Requirement: Converse Claude models that reject forced tool use

For Anthropic Bedrock IDs for Claude Sonnet 5.5, Opus 5.5, Opus 5.6, Sonnet 5.6, Fable 5.1 and Fable 5.2, required choice SHALL become auto; named choice SHALL become auto with only the named tool; each SHALL warn unsupported `toolChoice`. JSON schema responses SHALL use native output in `auto` when the model supports native output and the schema is representable. Otherwise, including in `jsonTool` mode, the provider SHALL use the system JSON instruction instead of the forced JSON tool.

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

#### Scenario: JSON response on regional Opus 5.5, Opus 5.6, Sonnet 5.6 and Fable 5.1 or 5.2

- **WHEN** regional Claude Opus 5.5, Opus 5.6, Sonnet 5.6, Fable 5.1 or Fable 5.2 receives a representable JSON response schema in auto mode
- **THEN** Opus 5.5, Opus 5.6 and Sonnet 5.6 SHALL use native output, and Fable 5.1 and Fable 5.2 SHALL use the system JSON instruction without a synthetic tool
- **AND** in jsonTool mode all of them SHALL use the system JSON instruction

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

#### Scenario: Fable 5.1, Fable 5.2, Opus 5.5, Opus 5.6 and Sonnet 5.6 effort mapping

- **WHEN** portable reasoning is `xhigh` on Claude Fable 5.1, Fable 5.2, Opus 5.5, Opus 5.6 or Sonnet 5.6 without explicit effort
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

- **WHEN** Claude Fable 5, Fable 5.1, Fable 5.2, Opus 5.5, Opus 5.6 or Sonnet 5.6, including regional or versioned Bedrock IDs, is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** the request SHALL use adaptive thinking
- **AND** for portable `none`, it SHALL preserve explicit provider effort or pass-through `output_config.effort` if present, preferring provider effort; otherwise it SHALL default to `low`
- **AND** for explicit disabled thinking, it SHALL NOT invent a default effort

#### Scenario: Incompatible effort is capped at high

- **WHEN** the effective effort is `xhigh` or `max` and thinking either becomes `between_tools` or remains disabled on a model that rejects disabled thinking above high effort
- **THEN** the provider SHALL lower the effort to `high` without dropping unrelated fields from `output_config`
- **AND** it SHALL warn `unsupported` with the feature path for the effective effort, either `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort` or `providerOptions.amazonBedrock.additionalModelRequestFields.output_config.effort`
