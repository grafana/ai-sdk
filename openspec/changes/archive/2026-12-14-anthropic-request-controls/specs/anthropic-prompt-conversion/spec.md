## ADDED Requirements

### Requirement: Assistant reasoning replay is optional and authenticated

The Anthropic adapter SHALL replay signed or redacted reasoning by default. `sendReasoning: false` SHALL suppress all assistant reasoning parts and report a warning for each omitted reasoning part, without changing the current thinking settings, other assistant content, or compaction replay. Reasoning is never eligible for an explicit cache breakpoint, even when a marker is attached. This preserves the eligibility-based budget instead of counting a marker that cannot appear on the wire.

#### Scenario: The caller suppresses reasoning and enables new thinking
- **WHEN** the prompt contains signed and redacted assistant reasoning and the call sets `sendReasoning: false` with adaptive thinking
- **THEN** the request SHALL contain neither historical reasoning block and SHALL still request adaptive thinking
- **AND** the caller's prompt SHALL remain unchanged

#### Scenario: Assistant reasoning cannot be authenticated
- **WHEN** replay is enabled and an assistant reasoning part has neither a signature nor redacted data
- **THEN** the provider SHALL omit it and report unsupported reasoning metadata

#### Scenario: Suppression leaves an empty assistant message
- **WHEN** all content in an assistant block is omitted due to reasoning replay policy
- **THEN** the provider SHALL omit that empty message

#### Scenario: An ineligible reasoning marker does not spend a breakpoint
- **WHEN** a reasoning part has an explicit marker and other parts carry four eligible markers
- **THEN** the request SHALL keep the four eligible markers whether reasoning replay is enabled or disabled
- **AND** a message-level marker SHALL warn without spending a breakpoint when the last source part (after empty-text filtering) is replayed reasoning

#### Scenario: Omission exposes the final assistant text as a prefill
- **WHEN** the final assistant block ends with ordinary text followed only by omitted reasoning, including in subsequent source messages
- **THEN** the provider SHALL trim that text under the final prefill rule, intentionally avoiding trailing whitespace that the pinned upstream converter would send and the endpoint rejects

## MODIFIED Requirements

### Requirement: Final assistant prefill text is trimmed

The provider SHALL filter empty assistant text before per-source caching. When the prompt ends in an assistant block it SHALL inspect the last emitting source message, skipping omitted reasoning at its end. It SHALL apply ECMAScript `String.prototype.trim()` only if the source ends with ordinary text after those skips and the last converted block before tool-use normalization is ordinary text. Other text SHALL keep its whitespace. Compaction follows its separate contract.

#### Scenario: Metadata-only text does not block prefill trimming
- **WHEN** the final assistant message contains `[text("Answer  "), text("")]` and the empty part carries provider options
- **THEN** the request SHALL emit only the `"Answer"` text block for that source message

#### Scenario: Final assistant text trims spaces and newlines
- **WHEN** the prompt ends with `RoleAssistant([text("Final prefill  \n")])`
- **THEN** the resulting Anthropic assistant message SHALL contain `OfText{Text: "Final prefill"}`

#### Scenario: Earlier assistant text preserves whitespace
- **WHEN** an assistant text part containing `"Earlier text  \n"` is followed by another prompt block or by another text part in the final assistant message
- **THEN** that earlier text SHALL remain exactly `"Earlier text  \n"` in the Anthropic request

#### Scenario: Text before a final non-text part preserves whitespace
- **WHEN** the final assistant message has content `[text("Calling tool  \n"), tool_call("c1", "search", {})]`
- **THEN** the resulting text block SHALL remain `OfText{Text: "Calling tool  \n"}`

#### Scenario: ECMAScript whitespace semantics are preserved
- **WHEN** the final ordinary assistant text is surrounded by U+FEFF byte order marks
- **THEN** the resulting text SHALL omit those marks, matching JavaScript `trim()`
- **AND WHEN** it is surrounded by U+0085 next-line characters
- **THEN** those characters SHALL remain, because JavaScript `trim()` does not remove them

### Requirement: Wire-format and public API are unchanged

The `provider.LanguageModel` interface, the `BuildParams` signature, and the SSE chunk types emitted by the orchestration layer SHALL remain unchanged. Apart from the prompt-conversion behaviors specified above, Anthropic request serialization SHALL remain byte-identical for unaffected prompts.

#### Scenario: Unaffected prompts produce identical wire requests
- **WHEN** a prompt does not exercise the prompt-conversion requirements above, including reasoning replay
- **THEN** the resulting Anthropic API request body SHALL be byte-identical to the pre-change output for the same input and unchanged request options
