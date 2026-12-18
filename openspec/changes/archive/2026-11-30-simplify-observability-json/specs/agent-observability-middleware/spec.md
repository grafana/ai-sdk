# Spec Delta

## ADDED Requirements

### Requirement: Number-preserving normalization for tool JSON

Agent Observability SHALL normalize tool-call inputs and tool input schemas with ordinary JSON decoding for recording and hook requests without rounding numbers or mutating the original input.

#### Scenario: Opaque payload stays opaque

- **WHEN** the mapper receives bytes that do not represent a complete JSON value
- **THEN** it SHALL return a copy of those bytes unchanged

### Requirement: Ordinary tool JSON comparison for hook reconstruction

Agent Observability SHALL compare normalized hook tool payloads as JSON values without rounding numbers. Provider discriminator and reconstruction checks SHALL still apply.

#### Scenario: Equivalent tool schema or payload retains the original

- **WHEN** a normalized tool schema or part payload differs only in whitespace outside strings or object member order, with the same number literal spellings, and exactly one original passes all reconstruction checks, including any applicable provider discriminator match
- **THEN** reconstruction SHALL keep the matched original tool or part unchanged, including its original bytes and provider fields

### Requirement: Signed reasoning metadata is unambiguous before reattachment

Reconstruction SHALL accept original Anthropic reasoning options only if the JSON object’s sole member is `signature`, with a non-empty string value.

#### Scenario: Repeated signature member fails closed

- **WHEN** reconstruction would reattach original Anthropic reasoning options with repeated spellings of the signature member after JSON unescaping
- **THEN** middleware SHALL return `ErrHookTransformFailed` without invoking the model

## MODIFIED Requirements

### Requirement: StreamRecorder accumulates streamed generation state

`StreamRecorder.Observe` SHALL accumulate `Generation.Output` from provider stream parts. `Generation()` SHALL contain an assistant message for accumulated model parts and tool-role messages for completed results. Assistant text, reasoning, tool-call, and media parts SHALL retain first-observed provider-event order. Finish reason SHALL come from the last `PartFinish`; every usage-bearing part SHALL use shared streaming aggregation.

#### Scenario: Stream usage preserves strongest values

- **GIVEN** usage is split across multiple stream parts
- **AND** the finish part omits some normalized counters
- **WHEN** the recorder produces a generation
- **THEN** its usage SHALL contain the counters the finish reports and, for the counters it omits, the strongest values observed earlier in its response segment, as supported by the Agent Observability usage schema

#### Scenario: Multi-finish usage follows the last finish

- **GIVEN** a stream emits several `PartFinish` parts, each reporting usage
- **WHEN** the recorder produces a generation
- **THEN** its usage SHALL be the last finish's segment usage under shared streaming usage aggregation
- **AND** counters SHALL NOT be summed or take the greatest value across segments

#### Scenario: Later finish reason wins

- **WHEN** a stream emits a `PartFinish` with tool calls and later a `PartFinish` with stop
- **THEN** the generation's stop reason SHALL map the later finish reason

#### Scenario: Reused text and reasoning IDs start new parts after a finish

- **GIVEN** one segment emits text and reasoning with ID `"0"` and ends with `PartFinish`
- **WHEN** the next segment emits text and reasoning that reuse ID `"0"`
- **THEN** the assistant output SHALL contain the first segment's parts followed by separate parts for the second segment
- **AND** the second segment's deltas SHALL NOT be appended to the first segment's parts

#### Scenario: Reasoning text accumulates across deltas

- **GIVEN** a stream that emits three `PartReasoningDelta` events with text fragments `"I "`, `"think "`, `"so"`
- **WHEN** `StreamRecorder.Observe` is called for each
- **AND** `StreamRecorder.Generation()` is called at end-of-stream
- **THEN** the resulting reasoning part in `Generation.Output` SHALL contain the concatenated reasoning text `"I think so"`

#### Scenario: Signature-only reasoning is omitted

- **GIVEN** a stream emits a reasoning block containing an Anthropic signature but no reasoning text
- **WHEN** `StreamRecorder.Generation()` is called
- **THEN** `Generation.Output` SHALL NOT contain an empty thinking part

#### Scenario: Text deltas concatenate

- **GIVEN** a stream emits `PartTextDelta{Text: "Hello, "}` then `PartTextDelta{Text: "world"}`
- **WHEN** the recorder is observed for each
- **THEN** the resulting assistant message's text part SHALL equal `"Hello, world"`

#### Scenario: Tool-call deltas accumulate by tool-call ID

- **GIVEN** a stream emits multiple `PartToolInputDelta` events for the same tool-call ID with incremental JSON argument fragments
- **WHEN** the recorder builds generation output
- **THEN** it SHALL normalize the non-empty final `PartToolCall.Input` if present, otherwise normalize the concatenated argument fragments

#### Scenario: Streamed media preserves observed assistant-part order

- **GIVEN** a stream interleaves supported file, text, reasoning, tool-call, and reasoning-file events
- **WHEN** the recorder observes the stream and produces a generation
- **THEN** the assistant output parts SHALL follow the order in which each part was first observed
- **AND** the first supported file event SHALL set `FirstChunkAt()` when no earlier payload-bearing event was observed

#### Scenario: Deltas and supported files accumulate into assistant parts
- **WHEN** `Observe` receives text, reasoning, tool-input, and supported file events
- **THEN** `PartTextDelta` SHALL append to the active assistant text part, non-empty `PartReasoningDelta` to reasoning, and `PartToolInputDelta` to the active tool-call part
- **AND** signature-only reasoning without visible text SHALL NOT produce a thinking part
- **AND** supported `PartFile` and `PartReasoningFile` SHALL map to media parts

#### Scenario: Preliminary tool results coalesce without collapsing completed results
- **WHEN** a stream emits tool results
- **THEN** preliminary updates SHALL coalesce by exact tool-call ID and tool name
- **AND** only completed tool results SHALL enter final output
- **AND** distinct completed results SHALL remain distinct even when an ID is reused

### Requirement: Normalized hook transforms are authoritative and reconstructable

Middleware SHALL adopt the pinned client's normalized hook semantics and SHALL NOT promise lossless validation of original wire responses. A non-nil normalized `TransformedInput` SHALL be an authoritative replacement, not a patch. An empty wire transform normalized to nil SHALL mean no transform. Invalid reconstruction SHALL fail closed with `ErrHookTransformFailed`; a non-nil transform without a usable prompt SHALL fail closed, while a system-only replacement is valid.

#### Scenario: Empty wire transform is a no-op

- **GIVEN** a non-empty original prompt
- **AND** the hook service returns an allow response with `transformed_input: {}`
- **WHEN** the pinned client normalizes that input to nil
- **THEN** the model SHALL receive the original call options unchanged

#### Scenario: Normalization precedes validation

- **GIVEN** an allow response with an unknown message role, a supported text part, and an unsupported payload-less part
- **WHEN** the pinned client normalizes the role to user and drops the unsupported part
- **THEN** the model SHALL receive the normalized user text
- **AND** the middleware SHALL NOT reject information no longer present in the decoded response

#### Scenario: Normalized message without usable content fails closed

- **GIVEN** the client returns a non-nil transform containing a message whose parts were all dropped
- **WHEN** the middleware reconstructs the normalized prompt
- **THEN** `ErrHookTransformFailed` SHALL be returned
- **AND** the inner model SHALL NOT be invoked

#### Scenario: Provider discriminator discarded during decoding

- **GIVEN** an original provider-executed tool call
- **AND** the normalized transform retains its ID, name, and payload but lacks its required provider discriminator
- **WHEN** the middleware reconstructs the normalized prompt
- **THEN** it SHALL fail closed rather than silently convert the call to a client-executed tool

#### Scenario: Removed assistant parts stay removed

- **GIVEN** an original assistant message containing signed reasoning, a tool call, and visible text
- **AND** the transformed assistant message retains the same reasoning and text but omits the tool call
- **WHEN** the transform is applied
- **THEN** only the unchanged reasoning part and transformed text SHALL be present
- **AND** the omitted tool call SHALL NOT be restored
- **AND** the unchanged reasoning part SHALL retain its original signature

#### Scenario: Multimodal transform fails closed

- **GIVEN** an original prompt containing text and undisclosed media
- **AND** the hook returns a transformed text message
- **WHEN** the transform is applied
- **THEN** `ErrHookTransformFailed` SHALL be returned
- **AND** the model SHALL NOT receive a prompt with the media silently removed

#### Scenario: Tool removal is applied

- **GIVEN** the original request exposes a tool
- **AND** `TransformedInput.Tools` omits that tool
- **WHEN** the transform is applied
- **THEN** the model SHALL receive transformed call options without that tool

#### Scenario: Hook replaces system prompt

- **GIVEN** `params.Prompt` contains system messages "be helpful" and "be concise"
- **AND** `EvaluateHook` returns a `TransformedInput` with `SystemPrompt: "internal-only assistant"`
- **WHEN** the transform is applied
- **THEN** the resulting prompt SHALL begin with a single system message whose text equals "internal-only assistant"
- **AND** the original system messages SHALL NOT appear in the prompt

#### Scenario: Client normalization may discard wire distinctions
- **WHEN** the pinned client normalizes a wire transform before middleware validation
- **THEN** unknown roles may become user roles, unsupported or empty parts may be dropped or normalized to text, JSON payloads may be recovered from base64 or strings, and part metadata may be discarded
- **AND** the client SHALL supply valid JSON or absence for tool JSON fields; middleware SHALL check reconstruction without revalidating their syntax

#### Scenario: Non-empty transformed system prompt becomes one system message
- **WHEN** a non-nil normalized transform has a non-empty `SystemPrompt`
- **THEN** that `SystemPrompt` SHALL become one system message

#### Scenario: Empty transformed system prompt removes original systems
- **WHEN** a non-nil normalized transform has an empty `SystemPrompt`
- **THEN** no original system message SHALL be carried forward

#### Scenario: Invalid normalized prompt content is rejected
- **WHEN** normalized transformed messages still contain invalid roles, part kinds, empty payloads, or unusable tool associations after client normalization
- **THEN** reconstruction SHALL fail with `ErrHookTransformFailed`

#### Scenario: Valid transformed messages retain order and omissions
- **WHEN** normalized transformed messages are valid for reconstruction
- **THEN** every message SHALL be rebuilt in returned order
- **AND** omitted assistant parts SHALL remain omitted without restoring an entire original assistant message based only on visible text

#### Scenario: System-only replacement is usable
- **WHEN** a non-nil normalized transform contains only a usable system prompt
- **THEN** the replacement SHALL be valid
