# ui-stream-consumer-cancellation Specification

## Purpose

Distinguish a consumer abandoning a composed UI stream from a producer abort or failure, while allowing cooperative producers to release their resources.

## Requirements

### Requirement: Composed streams accept explicit consumer cancellation
A context-aware composed stream SHALL preserve the existing receive-only channel API and finish once when the consumer cancels its context, even when output forwarding or a writer operation is blocked. The existing context-free constructor SHALL retain its behavior.

#### Scenario: Consumer stops after partial output
- **WHEN** a consumer cancels an active composed stream without a producer abort or failure
- **THEN** output closes and its finish callback runs once with `IsCancelled` true, `IsAborted` false, and the partial assembled message
- **AND** cancellation itself does not add an error or abort chunk

#### Scenario: Consumer abandons a full output buffer
- **WHEN** a consumer stops reading and cancels the context while the stream buffers are full
- **THEN** forwarding and blocked writes are released without requiring further reads

### Requirement: Producer outcomes retain their meaning
A producer abort or returned execution failure observed before consumer cancellation SHALL prevent the consumer-only indication. Normal completion SHALL NOT set that indication, including cancellation after the stream has finished. Assembly failures SHALL remain visible and SHALL prevent a consumer-only result.

#### Scenario: Abort or execution failure precedes cancellation
- **WHEN** the composed stream observes an abort, returned execution failure, or assembly failure before cancellation
- **THEN** the callback leaves `IsCancelled` false and preserves the existing abort and assembly error fields

#### Scenario: Framing does not declare a producer outcome
- **WHEN** an active producer writes an error or finish chunk and the consumer subsequently cancels
- **THEN** those chunks alone do not suppress `IsCancelled`

#### Scenario: Normal completion precedes cancellation
- **WHEN** a stream has completed and its consumer context is later cancelled
- **THEN** the callback is not called again and `IsCancelled` stays false

### Requirement: Cancellation reaches cooperative producers
The composed-stream writer SHALL expose a context that is cancelled when consumption is cancelled or the stream ends. Writes and merge reads SHALL return promptly on cancellation. Producers of merged channels SHALL use that context or their own cancellation mechanism to release resources.

#### Scenario: HTTP client disconnects
- **WHEN** a composed stream is bound to an HTTP request context and the client disconnects
- **THEN** the context-aware stream finishes with consumer cancellation and a producer observing the writer context exits
- **AND** an HTTP write failure alone does not synthesize consumer cancellation
