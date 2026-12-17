## MODIFIED Requirements

### Requirement: Unary message responses

A non-streaming request SHALL return one Anthropic `message` with `assistant`
role, text and `tool_use` content blocks in provider order, the canonical
catalog model ID, a generated message ID when the provider supplies none,
a stop reason and provider-reported usage. Reasoning content SHALL be omitted.
Unary responses and terminal stream deltas SHALL report `stop_sequence` only
when the mapped reason is `stop_sequence` and the provider reports an exact
match to a nonempty stop sequence from the current request. Otherwise the field SHALL be
null; the adapter SHALL NOT infer a match.
Stop reasons SHALL map: a tool-call finish to `tool_use`, a length finish to
`max_tokens`, a content-filter finish to `refusal`, a stop finish carrying the provider reason `pause_turn` or
`stop_sequence` to that reason, and any other stop to `end_turn`. An
unrepresented finish reason or content part SHALL fail with a fixed upstream
error. Usage SHALL report uncached input, output and, separately, cache read and
cache creation tokens, and SHALL NOT estimate counts the provider omits.

#### Scenario: Text response
- **WHEN** the provider returns text and a normal stop
- **THEN** the response has one `text` block, stop reason `end_turn`, and the provider's token counts

#### Scenario: Tool call response
- **WHEN** the provider returns a client function call
- **THEN** the response has a `tool_use` block with the call's ID, name and JSON input, and stop reason `tool_use`

#### Scenario: Refusal
- **WHEN** the provider finishes with content-filter, including Anthropic's raw `refusal`
- **THEN** unary and streamed messages finish normally with stop reason `refusal`, without an upstream error or client retry

#### Scenario: Cached input
- **WHEN** the provider reports total input tokens with cache read tokens
- **THEN** `input_tokens` excludes the cache read count and `cache_read_input_tokens` reports it

#### Scenario: Provider reports a matching stop sequence
- **WHEN** a response finishes on a caller-supplied stop sequence and the provider identifies the sequence that matched
- **THEN** unary JSON and the terminal stream delta report that string as `stop_sequence`
