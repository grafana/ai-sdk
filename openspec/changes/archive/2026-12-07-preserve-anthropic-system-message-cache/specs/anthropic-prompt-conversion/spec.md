## MODIFIED Requirements

### Requirement: System messages continue to flow into p.System

Initial system blocks SHALL use the top-level system prompt. Without `midConversationSystemMessages: true`, the first later system block without tool changes SHALL also be hoisted if no system block was already set. With the option true, later system blocks SHALL remain in conversation order and activate `mid-conversation-system-2026-04-07`. Each source message's cache control SHALL apply to its own text block. This placement rule applies to direct, Vertex and Foundry conversion.

#### Scenario: System message produces a system block, not a user message
- **WHEN** the prompt is `[RoleSystem("you are helpful"), RoleUser([text("hi")])]`
- **THEN** the resulting request SHALL have one entry in `System` with `Text == "you are helpful"` and exactly one `BetaMessageParam` with `Role: "user"`

#### Scenario: Two consecutive system messages each emit a system block
- **WHEN** the prompt is `[RoleSystem("a"), RoleSystem("b"), RoleUser([text("hi")])]`
- **THEN** the resulting request SHALL have two entries in `System` (`Text == "a"` then `Text == "b"`), and exactly one `BetaMessageParam` with `Role: "user"`

#### Scenario: Late system remains hoisted by default
- **WHEN** a user message is followed by the first system message with cache control and the option is absent or false
- **THEN** that system message SHALL become the top-level system prompt with its cache control
- **AND** its placement SHALL NOT add the mid-conversation system beta

#### Scenario: Opt-in keeps a late system message in order
- **WHEN** a user or assistant message is followed by a system message and `midConversationSystemMessages` is true
- **THEN** the system message SHALL remain in the messages array with its cache control and the mid-conversation system beta

#### Scenario: Opt-in does not move an initial system block
- **WHEN** the prompt begins with a system block and `midConversationSystemMessages` is true
- **THEN** the block SHALL still be the top-level system prompt

### Requirement: Wire-format and public API are unchanged

The `provider.LanguageModel` interface, the `BuildParams` signature, and the SSE chunk types emitted by the orchestration layer SHALL remain unchanged. Apart from the prompt-conversion behaviors specified above, Anthropic request serialization SHALL remain byte-identical for unaffected prompts.

#### Scenario: Unaffected prompts produce identical wire requests
- **WHEN** a prompt does not exercise grouping, tool-result-in-user-message conversion, assistant empty-text filtering, final assistant prefill whitespace normalization, assistant compaction serialization, client tool-use normalization, tool-result file references, system tool-change cache control, or explicit mid-conversation system placement
- **THEN** the resulting Anthropic API request body SHALL be byte-identical to the pre-change output for the same input

## ADDED Requirements

### Requirement: Cache control on tool-reference-only system messages

A supported system message containing only tool-reference changes SHALL apply its cache control to its last change, consuming one breakpoint for that source message. Earlier changes SHALL have no message-level cache marker. A text-bearing system message SHALL retain its cache control on its text block only. Vertex's ignored tool changes SHALL NOT acquire a marker or consume a breakpoint.

#### Scenario: Last removal carries the cache breakpoint
- **WHEN** a textless system message carries an addition followed by a removal and ephemeral cache control
- **THEN** only the removal SHALL carry the message's cache_control

#### Scenario: Last addition carries the cache breakpoint
- **WHEN** a textless system message carries a removal followed by an addition and cache control with a TTL
- **THEN** only the addition SHALL carry the cache_control including its TTL

#### Scenario: Text keeps its existing cache breakpoint
- **WHEN** a system message contains text, tool changes and cache control
- **THEN** only its text block SHALL carry that cache_control

#### Scenario: Consecutive source messages keep separate markers
- **WHEN** two consecutive textless system messages each have tool changes and cache control
- **THEN** the final change from each source message SHALL carry its own marker

#### Scenario: Breakpoint limit includes tool changes
- **WHEN** a textless tool-change system message follows four accepted cache breakpoints
- **THEN** its marker SHALL be omitted with the existing cache-limit warning

#### Scenario: Unsupported Vertex changes consume no marker
- **WHEN** Vertex conversion ignores a textless system message's tool changes
- **THEN** that message SHALL produce no system content or cache marker and SHALL preserve the existing unsupported-feature warning
