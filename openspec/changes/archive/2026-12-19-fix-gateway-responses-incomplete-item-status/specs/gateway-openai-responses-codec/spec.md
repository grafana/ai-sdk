# Spec Delta

## MODIFIED Requirements

### Requirement: Responses terminal events
A stream SHALL end in `response.completed` for stop or tool-calls, `response.incomplete` with reason `max_output_tokens` for length or `content_filter` for content filter, and `response.failed` for a failure while the request context is live. A provider error part SHALL terminate the response without consuming a later finish. A response finalized from a provider finish SHALL carry complete output and its reported usage. When the response ends `incomplete`, a `message` item that is the last output item SHALL have `status` `incomplete` in its `response.output_item.done` event and in the final response, and every other item SHALL keep `completed`.

#### Scenario: Length finish
- **WHEN** the provider finishes with a length reason
- **THEN** the last event SHALL be `response.incomplete` with `incomplete_details.reason: "max_output_tokens"`

#### Scenario: Cut-off message item
- **WHEN** the provider ends a text block and then finishes with a length or content filter reason
- **THEN** the `response.output_item.done` event for that message SHALL carry `status` `incomplete`, and so SHALL the item in the terminal response or the unary response
- **AND** a message followed by a complete function call, or any message under a stop finish, SHALL stay `completed`

#### Scenario: Stream error precedes a length finish
- **WHEN** the provider emits a recognized native error part after output, even when its message is empty, and a later finish reports length and usage
- **THEN** the stream SHALL end with a single `response.failed` using the existing public classification and SHALL NOT emit `response.incomplete`
- **AND** no usage from the later finish SHALL be projected

#### Scenario: Failure after a finish
- **WHEN** the provider finishes and then fails before it closes the stream
- **THEN** the stream SHALL end in `response.failed` alone, with every added item done and no `incomplete_details`

#### Scenario: Request context ends
- **WHEN** the client cancels or the request deadline passes during a stream
- **THEN** the codec SHALL stop writing without a terminal event, as the Chat Completions adapter does

#### Scenario: Usage
- **WHEN** the provider reports input, cached, output and reasoning tokens
- **THEN** `response.completed` SHALL carry `input_tokens`, `input_tokens_details.cached_tokens`, `input_tokens_details.cache_write_tokens` (zero when the provider does not report it), `output_tokens`, `output_tokens_details.reasoning_tokens` and `total_tokens`, equal to input plus output tokens, in `usage`
