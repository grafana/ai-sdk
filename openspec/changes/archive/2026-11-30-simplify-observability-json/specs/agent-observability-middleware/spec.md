# Spec Delta

## ADDED Requirements

### Requirement: Number-preserving normalization for tool JSON

Agent Observability SHALL normalize tool-call inputs and tool input schemas for recording and hook requests without rewriting JSON number literals. Normalization SHALL sort object keys and retain the last value for each decoded object name.

#### Scenario: Opaque payload stays opaque

- **WHEN** the mapper receives bytes that do not represent a complete JSON value
- **THEN** it SHALL return a copy of those bytes unchanged

### Requirement: Ordinary tool JSON comparison for hook reconstruction

Transformed tool-call inputs, tool results, and input schemas, when present as JSON, SHALL contain one complete JSON value. Comparison SHALL ignore formatting and object member order, use the last value per case-sensitive decoded name, retain array order, and compare number literals without coercion. The JSON comparison policy SHALL NOT replace provider discriminator or reconstruction checks.

#### Scenario: Equivalent tool schema or payload retains the original

- **WHEN** a normalized hook transform supplies a tool schema or retained part payload that differs only in object member order, formatting, or earlier values for a repeated decoded name
- **THEN** reconstruction SHALL keep the matched original tool or part unchanged, including its original bytes and provider fields

#### Scenario: Invalid suffix fails reconstruction

- **WHEN** a normalized transformed tool payload contains a valid value followed by another value or invalid JSON
- **THEN** middleware SHALL return `ErrHookTransformFailed` without invoking the model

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
