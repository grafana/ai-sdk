## ADDED Requirements

### Requirement: Verbatim SSE recording

New HTTP SSE recordings SHALL save the original response body in `input.sse` or contiguous `input-N.sse` files. Go and TypeScript SHALL replay these bytes verbatim as `text/event-stream`. Legacy JSONL fixtures and Bedrock storage remain unchanged.

#### Scenario: Recording eligibility

- **WHEN** an identity SSE HTTP response completes, the pinned SDK run succeeds, and the body ends with an LF-terminated blank line
- **THEN** the recorder stores the response bytes without rewriting event names, data, or delimiters
- **ELSE** the recorder reports failure without replacing existing fixtures
