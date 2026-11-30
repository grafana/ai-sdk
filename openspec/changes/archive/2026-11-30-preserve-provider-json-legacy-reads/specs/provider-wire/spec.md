## ADDED Requirements

### Requirement: Legacy provider-domain JSON is read-only compatibility

Go decoders SHALL retain the supported legacy read adapters for local provider-domain JSON while the encoders SHALL continue emitting the existing canonical forms. This policy SHALL NOT extend the strict HTTP or UI message-stream dialects or guarantee incidental acceptance of malformed inputs.

#### Scenario: Stored legacy prompt and unary content is loaded and saved
- **WHEN** an application reads well-formed untagged `DataContent` bytes/base64/URL, system-message text-part arrays, split tool-result output, flat tool-result file variants, or unary tool-call object input using the corresponding Go type
- **THEN** the payload SHALL remain readable, with canonical tagged file data, system strings, single-value tool outputs, and JSON-encoded unary input strings on write

#### Scenario: Stored legacy stream parts are loaded and saved
- **WHEN** an application reads well-formed `StreamPart` values with `fileData`, `responseId`, tool-result `output`, nested `source`, or `apiCallError` in their respective variants
- **THEN** the payload SHALL remain readable, with canonical tagged `data`, `id`, flat `result`/`isError`, flat source fields, and `error` on write

#### Scenario: Retiring a supported legacy read
- **WHEN** removal of a supported read form is proposed
- **THEN** removal SHALL require a separately approved release boundary and documented migration with loss and rollback considerations
