# openai-compatible-stream-termination Specification

## Purpose

Define how the OpenAI-compatible provider ends a streamed response that never
reported a finish reason.

## Requirements

### Requirement: A stream without a finish reason ends in error

The OpenAI-compatible provider SHALL report a streamed response that ends without a `finish_reason` as an error. It SHALL emit an error part with the message `openai: response stream ended without a finish reason` and SHALL end the stream with a `finish` part whose unified finish reason is `error`. A stream that reported a finish reason, or whose finish reason an earlier error already set, SHALL NOT receive this additional error.

#### Scenario: Stream cut before the finish reason

- **WHEN** a streamed response delivers text deltas and then reaches EOF or sends `[DONE]` without any chunk carrying `finish_reason`
- **THEN** the stream contains one error part with that message and ends with finish reason `error`
- **AND** `GenerateText` returns an error rather than the partial text as a successful result

#### Scenario: HTTP 200 body that is not an event stream

- **WHEN** the provider answers a streaming request with HTTP 200 and an HTML body
- **THEN** the stream contains the same error part and ends with finish reason `error`

#### Scenario: Normal completion is unaffected

- **WHEN** a chunk carries `finish_reason: "stop"` before the stream closes
- **THEN** no additional error part is emitted and the finish reason is `stop`

### Requirement: Only complete SSE events supply a finish reason

The Compatible provider SHALL consume UTF-8 SSE data events delimited by an empty line. It SHALL accept LF, CR and CRLF line endings, join consecutive or interleaved data fields with LF and discard pending incomplete event data at EOF. Existing finish and error handling SHALL act only on dispatched data. A CR-delimited empty line dispatches even if its CR is the last byte, unlike the pinned TypeScript reader which defers that CR until another read.

#### Scenario: Final finish frame missing an empty line

- **WHEN** a stream delivers complete text events followed by an incomplete event with a finish reason and usage
- **THEN** the incomplete event SHALL contribute neither a finish reason nor usage
- **AND** the existing missing-finish error SHALL be emitted if no previous event supplied a finish reason or error outcome

### Requirement: Bound one SSE event

The OpenAI-compatible provider SHALL bound one SSE event at 64 × 1024 × 1024 UTF-16 code units, counting data values and LF separators between data lines but not their field syntax. Pending non-data lines SHALL share the budget with accumulated data. The provider SHALL NOT impose a cumulative stream-size or event-count limit or expose a limit setting.

#### Scenario: Events fit individually

- **WHEN** the SSE data of each event is at or below the limit, including multi-line events at the exact limit
- **THEN** the provider SHALL process the complete events normally, even when the sum of their sizes exceeds the limit

#### Scenario: One event or pending line exceeds the limit

- **WHEN** event data or a pending line exceeds the limit, with or without a closing delimiter
- **THEN** the provider SHALL reject it without buffering excess data, regardless of HTTP read boundaries
- **AND** it SHALL emit a terminal, non-retryable stream error with an identifiable size-limit cause and a finish reason of `error`, without delivering partial or subsequent events
