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
- **WHEN** trailing reasoning in the final assistant message is omitted and ordinary text becomes its last retained part
- **THEN** the provider SHALL trim that text under the final prefill rule, rather than send whitespace that the endpoint rejects

## MODIFIED Requirements

### Requirement: Wire-format and public API are unchanged

The `provider.LanguageModel` interface, the `BuildParams` signature, and the SSE chunk types emitted by the orchestration layer SHALL remain unchanged. Apart from the prompt-conversion behaviors specified above, Anthropic request serialization SHALL remain byte-identical for unaffected prompts.

#### Scenario: Unaffected prompts produce identical wire requests
- **WHEN** a prompt does not exercise the prompt-conversion requirements above, including reasoning replay
- **THEN** the resulting Anthropic API request body SHALL be byte-identical to the pre-change output for the same input and unchanged request options
