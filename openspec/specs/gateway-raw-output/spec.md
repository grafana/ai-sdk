# gateway-raw-output Specification

## Purpose
Defines how the ProviderWire V4 Gateway passes a caller's `includeRawChunks` request to the selected model and writes native provider events as bounded, credential-projected `raw` stream events.

## Requirements

### Requirement: Caller-requested raw output

The ProviderWire V4 handler SHALL accept `includeRawChunks` from an authenticated caller and pass its value to the selected model as `IncludeRawChunks`, in unary and streaming calls, including configured fallback candidates. An absent value SHALL pass false. The request SHALL NOT be rejected as an unsupported capability. The flag SHALL reach the model unless the selected candidate's execution policy rejects it with `catalog.ErrUnsupportedRequest`; no policy rejects it today.

#### Scenario: Flag reaches the selected model
- **WHEN** an authenticated request sets `includeRawChunks` to true, false, or omits it
- **THEN** the selected model SHALL receive true, false, or false respectively

#### Scenario: Unary call requests raw output
- **WHEN** a unary request sets `includeRawChunks` to true
- **THEN** the handler SHALL execute the call and return its ordinary unary result with no raw part or new response field

### Requirement: Raw stream events

For streams with `includeRawChunks` set to true, the handler SHALL trim surrounding whitespace before validating raw values. It SHALL write each valid `PartRaw` value as `{"type":"raw","rawValue":<value>}` in provider order after credential projection. It SHALL drop a nonempty trimmed value with invalid JSON syntax, invalid UTF-8, unpaired escaped surrogates, or duplicate member names after unescaping, without ending the stream.

#### Scenario: Requested raw parts stream in order
- **WHEN** the adapter emits raw parts between normalized parts and the caller requested raw output
- **THEN** both the registered TypeScript client and the Go client SHALL receive the raw values in the same position relative to normalized parts

#### Scenario: Raw part without a usable value
- **WHEN** the raw value is nonempty after trimming surrounding whitespace and has invalid JSON syntax, invalid UTF-8, an unpaired escaped surrogate, or a duplicate member name after unescaping
- **THEN** the handler SHALL drop it and continue the stream

### Requirement: Raw parts without a value

When a streaming request set `includeRawChunks` to true, a `PartRaw` without a value, meaning a value that is absent, empty or whitespace-only, SHALL be written in provider order as `{"type":"raw"}` with no `rawValue` member.

#### Scenario: Raw part without a value
- **WHEN** the caller requested raw output and the adapter emits a raw part with no value, as for a native frame that was not valid JSON
- **THEN** the handler SHALL write `{"type":"raw"}` in provider order and continue the stream
- **AND** the registered TypeScript client SHALL receive a raw part with no value, and the Go client a raw part with a nil value, in the same position

### Requirement: Raw output is opt-in

When a streaming request did not set `includeRawChunks` to true, the handler SHALL drop every `PartRaw` without ending the stream.

#### Scenario: Unrequested raw parts are dropped
- **WHEN** the adapter emits raw parts and the caller omitted `includeRawChunks` or set it false
- **THEN** the SSE body SHALL contain no raw event and the stream SHALL finish normally

### Requirement: Raw events are not size-limited

Raw events SHALL NOT be counted against a part limit or bounded by a frame size, and SHALL NOT be truncated.

#### Scenario: Oversized raw event
- **WHEN** a requested raw event encodes to a frame above the former 1 MiB limit
- **THEN** the complete raw event SHALL be written in order and the stream SHALL continue to its finish

### Requirement: Raw credential projection

Before writing a raw event, the handler SHALL remove credential-bearing fields that a provider echoes from the request. Every JSON object of type `mcp` anywhere in the value, after key unescaping, is treated as an echoed MCP tool definition: the handler SHALL delete its `authorization`, replace non-null `headers` with null, and redact its `server_url` as described below. All other fields SHALL keep their JSON values, including large numbers.

#### Scenario: OpenAI Responses echo of MCP tools
- **WHEN** a raw `response.created` value echoes an MCP tool with headers and a credential-bearing server URL
- **THEN** the written raw event SHALL contain null headers and the server URL without userinfo or credential query keys, and its other fields unchanged
- **AND** whitespace, key order and string escaping MAY differ from the native bytes

### Requirement: Raw MCP server URL redaction

For an echoed MCP tool definition, the handler SHALL remove userinfo and the `access_token`, `api_key`, `X-Amz-Credential`, `X-Amz-Signature` and `X-Amz-Security-Token` query keys (case-insensitive) from a string `server_url`. A non-null `server_url` that is not a string, or whose URL or query cannot be parsed, SHALL be deleted; a null `server_url` SHALL be kept.

#### Scenario: Unusable or null server URL
- **WHEN** an echoed MCP tool has a non-null `server_url` that is not a string or cannot be parsed, or a null `server_url`
- **THEN** the written raw event SHALL omit the unusable `server_url` and keep the null `server_url`

### Requirement: Raw values stay out of Gateway telemetry

Gateway logs, metrics and metadata-only Agent Observability exports SHALL NOT contain raw part values, whether or not the caller requested raw output.

#### Scenario: Requested raw stream is observed
- **WHEN** a requested raw stream passes through the Gateway's model observability wrapper
- **THEN** the raw part SHALL reach the handler unchanged and no raw value SHALL appear in logs, metrics or the exported generation
