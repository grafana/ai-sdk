# Spec Delta

## MODIFIED Requirements

### Requirement: Model capabilities lookup

The system SHALL provide unexported `getModelCapabilities(modelID string)` returning model metadata without rewriting the request ID. Specific family checks SHALL precede generic Claude 4 checks, and Sonnet 5.5 SHALL precede Sonnet 5. Classification SHALL distinguish disabled-thinking rejection from budget-thinking rejection. Boolean capabilities not explicitly enabled in a classification SHALL be false; bare Sonnet/Opus 4 SHALL remain unknown-Claude.

#### Scenario: Known model claude-opus-4-7
- **WHEN** `getModelCapabilities` is called with model ID `claude-opus-4-7`
- **THEN** it SHALL return maxOutputTokens=128000, supportsAdaptiveThinking=true, supportsStructuredOutput=true, rejectsSamplingParams=true, supportsXHighEffort=true, rejectsBudgetThinking=true, isKnownModel=true

#### Scenario: Known model claude-sonnet-5-5
- **WHEN** `getModelCapabilities` is called with `claude-sonnet-5-5`, `anthropic.claude-sonnet-5-5` or `global.anthropic.claude-sonnet-5-5`
- **THEN** it SHALL return maxOutputTokens=128000, supportsAdaptiveThinking=true, supportsStructuredOutput=true, rejectsSamplingParams=true, supportsXHighEffort=true, rejectsThinkingDisabledAboveHighEffort=true, rejectsThinkingDisabled=true, rejectsBudgetThinking=true, rejectsForcedToolUse=true, supportsBetweenToolsThinking=true, isKnownModel=true

#### Scenario: Claude Sonnet 5 keeps disabled thinking and forced tool use
- **WHEN** `getModelCapabilities` is called with `claude-sonnet-5`
- **THEN** rejectsBudgetThinking SHALL be true, and rejectsThinkingDisabled, rejectsForcedToolUse and supportsBetweenToolsThinking SHALL be false

#### Scenario: Known model claude-sonnet-4-6
- **WHEN** `getModelCapabilities` is called with model ID `claude-sonnet-4-6`
- **THEN** it SHALL return maxOutputTokens=128000, supportsAdaptiveThinking=true, supportsStructuredOutput=true, isKnownModel=true

#### Scenario: Known model with date suffix
- **WHEN** `getModelCapabilities` is called with model ID `claude-sonnet-4-5@20250929`
- **THEN** it SHALL return maxOutputTokens=64000, supportsAdaptiveThinking=false, supportsStructuredOutput=true, isKnownModel=true

#### Scenario: Known model claude-opus-4-1
- **WHEN** `getModelCapabilities` is called with model ID `claude-opus-4-1`
- **THEN** it SHALL return maxOutputTokens=32000, supportsAdaptiveThinking=false, supportsStructuredOutput=true, isKnownModel=true

#### Scenario: Known model claude-3-haiku
- **WHEN** `getModelCapabilities` is called with model ID `claude-3-haiku`
- **THEN** it SHALL return maxOutputTokens=4096, supportsAdaptiveThinking=false, supportsStructuredOutput=false, isKnownModel=true

#### Scenario: Older sonnet model
- **WHEN** `getModelCapabilities` is called with model ID `claude-sonnet-4-0`
- **THEN** it SHALL return maxOutputTokens=64000, supportsAdaptiveThinking=false, supportsStructuredOutput=false, isKnownModel=true

#### Scenario: Direct date and resolved Vertex date for the same base model
- **WHEN** `getModelCapabilities` is called with `claude-sonnet-4-20250514` or `claude-sonnet-4@20250514`
- **THEN** both SHALL return maxOutputTokens=64000, supportsAdaptiveThinking=false, supportsStructuredOutput=false, rejectsSamplingParams=false, isKnownModel=true

#### Scenario: Opus base model with Vertex date
- **WHEN** `getModelCapabilities` is called with `claude-opus-4@20250514`
- **THEN** it SHALL return maxOutputTokens=32000, supportsAdaptiveThinking=false, supportsStructuredOutput=false, rejectsSamplingParams=false, isKnownModel=true

#### Scenario: Specific Claude 4 and Claude 5 precede base-family checks
- **WHEN** `getModelCapabilities` is called with `claude-sonnet-4-5-20250929`, `claude-opus-4-6`, or `claude-sonnet-5`
- **THEN** each SHALL retain its specific row's capabilities rather than the generic Claude 4 base-family defaults

#### Scenario: Unknown Claude base name lacks the boundary
- **WHEN** `getModelCapabilities` is called with `claude-sonnet-4`
- **THEN** it SHALL remain unknown with maxOutputTokens=128000, supportsAdaptiveThinking=true and rejectsSamplingParams=true

#### Scenario: Unknown model
- **WHEN** `getModelCapabilities` is called with model ID `some-future-model`
- **THEN** it SHALL return maxOutputTokens=4096, supportsAdaptiveThinking=false, supportsStructuredOutput=false, isKnownModel=false

#### Scenario: Sonnet 5.5 capability classification

- **WHEN** an ID contains `claude-sonnet-5-5`
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, sampling rejected, xhigh effort supported, disabled thinking rejected above high effort, disabled and budget thinking rejected, forced tool use rejected, `between_tools` thinking supported, known; boolean capabilities not enabled here SHALL be false

#### Scenario: Opus 5.5 does not inherit the Opus 5 budget-thinking rejection

- **WHEN** an ID names `claude-opus-5-5`, `claude-fable-5-1`, or `claude-fable-5-2`, including dated and provider-prefixed IDs
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, sampling rejected, xhigh effort supported, disabled and budget thinking rejected, forced tool use rejected, and known
- **AND** it SHALL NOT report support for between-tools thinking

#### Scenario: Opus 5 capability classification

- **WHEN** an ID contains `claude-opus-5` and does not contain `claude-opus-5-5`
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, sampling and budget-based thinking rejected, xhigh effort supported, disabled thinking rejected above high effort, known; boolean capabilities not enabled here SHALL be false

#### Scenario: Haiku 5.5 capability classification

- **WHEN** an ID identifies `claude-haiku-5-5`, including a resolved Vertex ID
- **THEN** metadata SHALL report 128000 max output, adaptive thinking and structured output supported, sampling and budget-based thinking rejected, xhigh effort supported, disabled thinking rejected only above high effort, and known
- **AND** metadata SHALL NOT reject forced tool use or report support for `between_tools`

#### Scenario: Base Fable 5 capability classification

- **WHEN** an ID contains `claude-fable-5` followed by the end of the ID, `@`, or `-` and exactly eight ASCII digits followed by the end of the ID, `-`, `@`, or `:`
- **THEN** metadata SHALL report 128000 max output, adaptive thinking and structured output supported, sampling rejected, xhigh effort supported, both disabled and budget-based thinking rejected, and known
- **AND** metadata SHALL NOT reject forced tool use or report support for `between_tools`
- **AND** the base model's restrictions SHALL NOT be inferred from a shared prefix alone for other Fable 5 versions or arbitrary suffixes

#### Scenario: General Claude 4.7, 4.8 and Sonnet 5 capability classification

- **WHEN** an ID contains `claude-opus-4-8`, `claude-opus-4-7`, or `claude-sonnet-5` but does not match Sonnet 5.5
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, sampling and budget-based thinking rejected, xhigh effort supported, known; boolean capabilities not enabled here SHALL be false

#### Scenario: Claude 4.6 capability classification

- **WHEN** an ID contains `claude-sonnet-4-6` or `claude-opus-4-6`
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, known; sampling not rejected; boolean capabilities not enabled here SHALL be false

#### Scenario: Claude 4.5 capability classification

- **WHEN** an ID contains `claude-sonnet-4-5`, `claude-opus-4-5`, or `claude-haiku-4-5`
- **THEN** metadata SHALL report 64000 max output, structured output, known; no adaptive thinking or sampling rejection; boolean capabilities not enabled here SHALL be false

#### Scenario: Opus 4.1 capability classification

- **WHEN** an ID contains `claude-opus-4-1`
- **THEN** metadata SHALL report 32000 max output, structured output, known; no adaptive thinking or sampling rejection; boolean capabilities not enabled here SHALL be false

#### Scenario: Base Sonnet 4 capability classification

- **WHEN** an ID matches `claude-sonnet-4` immediately followed by `-` or `@` and no more-specific family
- **THEN** metadata SHALL report 64000 max output, known; no adaptive thinking, structured output or sampling rejection; boolean capabilities not enabled here SHALL be false

#### Scenario: Base Opus 4 capability classification

- **WHEN** an ID matches `claude-opus-4` immediately followed by `-` or `@` and no more-specific family
- **THEN** metadata SHALL report 32000 max output, known; no adaptive thinking, structured output or sampling rejection; boolean capabilities not enabled here SHALL be false

#### Scenario: Haiku 3 capability classification

- **WHEN** an ID contains `claude-3-haiku`
- **THEN** metadata SHALL report 4096 max output, known; no adaptive thinking, structured output or sampling rejection; boolean capabilities not enabled here SHALL be false

#### Scenario: Legacy Claude capability classification

- **WHEN** an ID belongs to legacy Claude 2/3/instant families and no more-specific family
- **THEN** metadata SHALL report 4096 max output and not known; boolean capabilities not enabled here SHALL be false

#### Scenario: Unknown Claude capability classification

- **WHEN** an ID contains `claude-` but matches no known or legacy family, including bare `claude-sonnet-4` and `claude-opus-4`
- **THEN** metadata SHALL report 128000 max output, adaptive and structured output, sampling rejected, xhigh effort supported, disabled thinking rejected above high effort, not known; boolean capabilities not enabled here SHALL be false

#### Scenario: Non-Claude capability classification

- **WHEN** an ID matches none of the Claude classifications
- **THEN** metadata SHALL report 4096 max output and not known; boolean capabilities not enabled here SHALL be false

### Requirement: Forced tool choice fallback

For direct Anthropic and Vertex without a JSON response tool, the provider SHALL downgrade forced choices if the model rejects them or the resolved thinking type is `enabled`. Required choice SHALL become `auto`; named choice SHALL become `auto` with only the named tool, matched after name mapping. Each downgrade SHALL emit one unsupported `toolChoice` warning advising callers to instruct the model in the prompt and verify the call.

#### Scenario: Required tool choice on Sonnet 5.5
- **WHEN** `claude-sonnet-5-5` is called with two function tools and tool choice `required`
- **THEN** the request SHALL contain `tool_choice: {type: "auto"}` and both tools
- **AND** one unsupported `toolChoice` warning SHALL be emitted

#### Scenario: Named tool choice on Sonnet 5.5
- **WHEN** `claude-sonnet-5-5` is called with tools `weather` and `search` and tool choice `tool` named `search`
- **THEN** the request SHALL contain `tool_choice: {type: "auto"}` and only the `search` tool
- **AND** one unsupported `toolChoice` warning SHALL name `search`

#### Scenario: Required or named choice with budget-based thinking
- **WHEN** a model accepts forced choices but explicit thinking or portable reasoning resolves to `thinking.type: enabled`
- **THEN** a required choice SHALL become `auto` with all tools, and a named choice SHALL become `auto` with only the selected tool
- **AND** one unsupported `toolChoice` warning SHALL be emitted

#### Scenario: Opus 5.5 budget thinking keeps automatic tool choice
- **WHEN** `claude-opus-5-5` is called with a function tool, tool choice `required`, and `thinking: {type: "enabled", budgetTokens: 1024}`
- **THEN** the request SHALL send adaptive thinking without a budget, use `tool_choice` type `auto`, and warn about both substitutions

#### Scenario: Adaptive thinking does not downgrade a forced choice
- **WHEN** a model accepts forced choices and the effective thinking type is `adaptive`, whether requested explicitly or normalized from budget-based thinking
- **THEN** required and named choices SHALL stay forced and SHALL NOT emit a `toolChoice` warning

#### Scenario: Forced caller choice with the JSON response tool
- **WHEN** `claude-sonnet-5-5` uses the JSON response tool with caller tools and tool choice `required` or `tool`
- **THEN** the `json` tool SHALL follow all supported caller tools for `required`, or only the selected tool for `tool`, with `tool_choice: {type: "auto", disable_parallel_tool_use: true}`
- **AND** exactly one unsupported `toolChoice` warning, for `required`, SHALL be emitted

#### Scenario: Sonnet 5 keeps forced tool use
- **WHEN** `claude-sonnet-5` is called with tool choice `required`
- **THEN** the request SHALL contain `tool_choice: {type: "any"}`
