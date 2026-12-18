# Spec Delta

## MODIFIED Requirements

### Requirement: Recoverable malformed Responses stream events

Malformed JSON SSE SHALL emit nonretryable error without discarding later decodable events. Transport/setup SHALL retain preflight error classification during lookahead. At most one finish SHALL follow pending-input flush. Malformed-frame error SHALL survive completed/incomplete responses with their usage/metadata. SDK transport/auth SHALL stay in control, but the adapter SHALL own bounded framing and streaming response-body cleanup.

#### Scenario: Malformed events surround valid output
- **WHEN** malformed JSON occurs before and after valid tool or text events
- **THEN** errors and valid output retain their order through one HTTP request
- **AND** subsequent valid events remain visible
- **AND** the final finish reason is error, including when malformed data follows a completion event

#### Scenario: Provider bypasses registered SDK framing decoders
- **WHEN** an SDK client has a custom decoder registered and hands an SSE response body off to the provider
- **THEN** the provider SHALL decode standard SSE within the Responses limit without invoking a vendor-registered framing decoder
- **AND** the provider SHALL close the same response body once on completion, cancellation, or failure
