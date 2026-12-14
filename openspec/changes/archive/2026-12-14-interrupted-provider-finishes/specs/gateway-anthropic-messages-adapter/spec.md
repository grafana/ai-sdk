# Spec Delta

## MODIFIED Requirements

### Requirement: Incremental Messages streaming

A streaming request SHALL emit Anthropic SSE events as provider parts arrive:
`message_start`, content block start, delta and stop events, then
`message_delta` carrying the stop reason and cumulative usage, then
`message_stop`. Text SHALL stream as `text_delta` and client tool input as
`input_json_delta`. Each tool input SHALL retain its own block index so
interleaved deltas and deferred end parts address the correct block. A tool
input end SHALL close only the block identified by that part. A lifecycle the
adapter cannot represent, a provider error part, or a runtime failure after the
stream starts SHALL end the stream with an `error` event and no `message_stop`.
Cancellation SHALL cancel provider execution and SHALL NOT synthesize a
successful completion. Frames SHALL be flushed as they are written, and the
response SHALL include `X-Accel-Buffering: no` to disable nginx response buffering.

#### Scenario: Text then tool use
- **WHEN** the provider streams text followed by a tool call
- **THEN** the client receives a text block with its deltas, then a `tool_use` block with its partial JSON deltas, then `message_delta` with stop reason `tool_use` and `message_stop`

#### Scenario: Parallel tool calls
- **WHEN** two tool inputs start before either ends, with sequential or interleaved deltas
- **THEN** each call keeps its own input JSON and block index, each end closes that call's block, and the stream emits `message_stop` after the tool-call finish

#### Scenario: Failure after the stream starts
- **WHEN** the provider reports an error after content has been sent
- **THEN** the stream ends with an `error` event, no further candidate is tried, and no `message_stop` is sent

#### Scenario: Caller cancels
- **WHEN** the client disconnects mid-stream
- **THEN** provider execution is canceled and the adapter writes no completion

#### Scenario: Truncated upstream stream
- **WHEN** the provider closes its stream without a finish part
- **THEN** the adapter emits a fixed upstream-failure `api_error`, not an internal-error message, and no `message_stop`

#### Scenario: Interrupted provider finish
- **WHEN** an otherwise valid `interrupted` finish abandons open blocks, or the provider closes the stream after an otherwise valid `interrupted` finish with no open blocks
- **THEN** the adapter emits its fixed upstream-failure `api_error` where writable without `message_delta` or `message_stop`
- **AND** a finish with an invalid shape, an unfinished tool preview, or open blocks under any other finish reason still fails lifecycle validation

#### Scenario: Interruption between closed segments
- **WHEN** an otherwise valid `interrupted` finish leaves no open blocks and a later valid provider segment completes successfully
- **THEN** the adapter can continue that stream and emits the successful finish only for the later segment

#### Scenario: Setup deadline
- **WHEN** the request deadline expires while the provider stream is being established
- **THEN** the adapter returns HTTP 504 with a fixed Anthropic timeout error before sending any SSE headers

#### Scenario: Setup failure
- **WHEN** the model cannot be selected or the stream cannot be established
- **THEN** the adapter returns a fixed Anthropic error with the mapped status instead of an event stream

#### Scenario: Headers precede SSE events
- **WHEN** the provider stream is established successfully but no Messages event is ready
- **THEN** the adapter SHALL commit and flush SSE response headers without synthesizing a body event
