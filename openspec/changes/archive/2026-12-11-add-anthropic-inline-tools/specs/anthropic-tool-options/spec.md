## ADDED Requirements

### Requirement: Mid-conversation inline tool definitions

Anthropic tool additions SHALL accept a function or provider tool by value, without a top-level declaration. They SHALL emit a `tool_definition` using ordinary tool conversion. Removals SHALL remain references. Initial-system additions SHALL be ignored with a warning, and Vertex SHALL preserve its unsupported-feature warning.

#### Scenario: Function and provider definitions

- **WHEN** a late system message adds a function or supported provider tool by value
- **THEN** generate and stream requests SHALL emit its native definition and the inline-tools-2026-09-15 beta
- **AND** a reference in the same message SHALL NOT additionally require the reference-only beta

#### Scenario: Unsupported computer definition

- **WHEN** an inline provider tool ID starts with `anthropic.computer_`
- **THEN** the addition SHALL be ignored with a warning directing the caller to declare it and add it by reference

#### Scenario: Initial and unsupported transport additions

- **WHEN** an inline addition occurs in the initial system block or on Vertex
- **THEN** it SHALL NOT appear in outgoing messages and the corresponding warning SHALL remain visible

### Requirement: Inline replay stability and name mapping

Inline definitions SHALL be identical across generate and stream unless explicit tool options differ. Inline provider names SHALL participate in request and response mapping, with declared tools taking precedence. Tools present only inline SHALL still activate tool-choice and parallel-use settings.

#### Scenario: Streaming defaults do not alter history

- **WHEN** the same function definition without explicit eager streaming is replayed in generate and stream
- **THEN** neither definition SHALL add eager_input_streaming merely because the call is streaming

#### Scenario: Provider alias and declared precedence

- **WHEN** an inline provider tool has a custom name
- **THEN** references, historical calls, and responses SHALL use the normal provider/custom mapping
- **AND** a declared tool sharing its native name SHALL take precedence for reverse mapping

#### Scenario: Inline-only tools retain request settings

- **WHEN** a request contains inline tools without top-level tools and specifies a tool choice or parallel-use setting
- **THEN** that setting SHALL remain effective under the normal Anthropic choice rules

### Requirement: Inline definitions respect fallback tool restrictions

When named choice becomes auto or JSON-tool fallback widens a named or none choice, emitted inline definitions SHALL be checked before HTTP. None SHALL reject all definitions. Named JSON fallback SHALL require both the selected SDK name and expected native name; ordinary named fallback SHALL require the selected name. Ignored initial definitions SHALL NOT trigger rejection.

#### Scenario: Conflicting historical definition

- **WHEN** an unselected inline definition is replayed from history with a restricted choice that widens through fallback
- **THEN** conversion SHALL fail before a provider request is sent

#### Scenario: Matching and unrestricted definitions

- **WHEN** a definition respects the selected tool or the caller choice is unrestricted
- **THEN** conversion SHALL succeed under the ordinary tool conversion rules

### Requirement: Inline definition cache boundary

For a system message emitting an inline definition, text SHALL carry the message cache marker when present. With no text, the last tool change SHALL carry it unless that definition already has its own marker. Definition markers SHALL retain ordinary cache validation and SHALL NOT be duplicated on the enclosing addition. Requests with inline tools SHALL allocate the shared cache budget to prompt markers before declared-tool markers.

#### Scenario: Definition marker wins

- **WHEN** a textless system message and its final inline definition each specify cache control
- **THEN** only the definition marker SHALL be emitted at that boundary

#### Scenario: Message marker falls on last change

- **WHEN** a textless system message contains an inline definition followed by a removal and specifies cache control
- **THEN** the removal SHALL carry the message marker

#### Scenario: Shared cache budget preserves the inline prefix

- **WHEN** a request has one cached inline definition and four cached declared tools
- **THEN** the inline definition and first three declared tools SHALL retain their markers, and the last declared marker SHALL be dropped with a warning

## MODIFIED Requirements

### Requirement: Tool choice none keeps tools

Outside the JSON-tool fallback, when `ToolChoice` is `none` and the request has declared or inline tools, `buildParams` SHALL keep the tools and set `tool_choice` to `{"type":"none"}` on the direct and Vertex transports, so tool definitions stay in the prompt cache prefix. `DisableParallelToolUse` SHALL NOT replace it. Without declared or inline tools, `tool_choice` SHALL be omitted. Upstream `@ai-sdk/anthropic` removes the tools on this route; `test/conformance/upstream.yaml` records the difference.

#### Scenario: None with tools

- **WHEN** a request outside the JSON-tool fallback has a function tool and `ToolChoice` is `none`
- **THEN** the tools SHALL be sent and `tool_choice` SHALL be `{"type":"none"}`

#### Scenario: None without tools

- **WHEN** a request outside the JSON-tool fallback has neither declared nor inline tools and `ToolChoice` is `none`
- **THEN** `tool_choice` SHALL be omitted
