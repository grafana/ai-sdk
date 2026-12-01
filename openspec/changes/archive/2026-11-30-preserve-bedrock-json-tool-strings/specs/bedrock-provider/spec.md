## MODIFIED Requirements

### Requirement: Non-streaming response conversion

For `DoGenerate`, the provider SHALL decode the JSON response body and convert it into `provider.GenerateResult` with `Content`, `FinishReason`, `Usage`, `Response`, and optional `ProviderMetadata`.

#### Scenario: Text response

- **WHEN** the response `output.message.content` contains a `{text: "hello"}` block
- **THEN** the `Content` array includes a `ContentPart{Type: text, Text: "hello"}`

#### Scenario: Tool call response

- **WHEN** the response contains a `{toolUse: {toolUseId, name, input}}` block other than the injected `json` tool
- **THEN** the `Content` array includes a `ToolCallPart` with the same id, name, and JSON-stringified input

#### Scenario: Synthetic JSON-tool response

- **WHEN** the response invokes the injected `json` tool with valid JSON input and reports `tool_use`
- **THEN** the provider SHALL surface the input as JSON text, not as a tool-call part, and report unified `stop` with raw `tool_use`

#### Scenario: Real separators and literal backslash sequences

- **WHEN** the formatter quotes a property name or string value from the injected `json` tool's input as unary text
- **THEN** it SHALL emit real U+2028/U+2029 separators as characters and keep literal backslashes escaped so parsing the text recovers both forms

#### Scenario: Reasoning content with signature

- **WHEN** the response contains `reasoningContent.reasoningText` with `text` and `signature`
- **THEN** the `Content` array includes a reasoning part carrying the text, and provider metadata records the signature under `amazonBedrock`

#### Scenario: Redacted reasoning

- **WHEN** the response contains `reasoningContent.redactedReasoning.data`
- **THEN** the `Content` array includes a reasoning part with empty text and provider metadata carrying `redactedData`

#### Scenario: Usage with cache tokens

- **WHEN** the response usage has `inputTokens=10`, `outputTokens=20`, `cacheReadInputTokens=3`, `cacheWriteInputTokens=5`
- **THEN** `Usage.InputTokens.Total = 18`, `noCache = 10`, `cacheRead = 3`, `cacheWrite = 5`, and `OutputTokens.Total = 20`

#### Scenario: Finish reason mapping

- **WHEN** the response `stopReason` is `end_turn`, `max_tokens`, `tool_use` (without a synthetic `json` tool result), `content_filtered`, or `guardrail_intervened`
- **THEN** the `FinishReason.Unified` is `stop`, `length`, `tool-calls`, `content-filter`, `content-filter` respectively
