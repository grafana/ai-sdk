## MODIFIED Requirements

### Requirement: Native transport metadata reaches core results

For completed native Anthropic and OpenAI steps, StreamText, GenerateText, and ToolLoopAgent SHALL expose actual HTTP response headers and SHALL omit the step's request body unless request-body retention is enabled. The adapter SHALL enrich its existing response-metadata part with HTTP headers rather than emit a duplicate metadata part. Raw administrative parts SHALL NOT become model output, step content, or tool execution authority.

#### Scenario: Completed high-level result exposes transport context
- **WHEN** StreamText, GenerateText, or ToolLoopAgent completes a native provider call with captured outbound JSON and an identity metadata event, without enabling request-body retention
- **THEN** the completed step's `Request.Body` is absent and its `Response.Headers` equal the HTTP headers
- **AND** the final response accessor exposes the final completed step's headers

#### Scenario: Explicit opt-in exposes the captured request body
- **WHEN** a caller enables `RequestBody` through `WithInclude` and the adapter captures outbound JSON
- **THEN** the completed step's `Request.Body` equals the captured outbound JSON
- **AND** its `Response.Headers` still equal the HTTP headers

#### Scenario: Multiple steps retain separate exchanges
- **WHEN** a tool loop with request-body retention enabled completes two provider steps with different HTTP response headers and request bodies
- **THEN** each step retains its own transport metadata without later-call mutation
