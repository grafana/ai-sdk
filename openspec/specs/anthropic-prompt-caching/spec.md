## Purpose

Define Anthropic prompt-caching behavior across messages, content parts, tools, cache-control TTLs, breakpoint limits, message-to-last-part cache-control cascading, and streaming usage metrics.

## Requirements

### Requirement: Cache control extraction from ProviderOptions

The Anthropic provider SHALL extract cache annotations from each message, content part, or tool's `ProviderOptions["anthropic"]` using `provider.ResolveOption` for typed `AnthropicOptions`/cache-control values and round-tripped `RawProviderOption` from SSE responses. Raw JSON SHALL accept both `cacheControl` and `cache_control`, preferring `cacheControl` when both occur.

#### Scenario: cache_control set on a system message
- **WHEN** a `SystemMessage` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API `system` block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on a user text content part
- **WHEN** a `TextContentPart` within a `UserMessage` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API text block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on an image content part
- **WHEN** a `FileContentPart` with image media type has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API image block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on a file content part
- **WHEN** a `FileContentPart` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API document block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on a tool call content part
- **WHEN** a `ToolCallContentPart` within an `AssistantMessage` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API tool_use block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on a tool result content part
- **WHEN** a `ToolResultContentPart` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API tool_result block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: cache_control set on a tool definition
- **WHEN** a `Tool` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"`
- **THEN** the resulting Anthropic API tool definition SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: snake_case key accepted in round-tripped raw options
- **WHEN** a content part has a `RawProviderOption` at key `"anthropic"` with JSON containing `"cache_control"` key and no `"cacheControl"` key
- **THEN** the provider SHALL use the `cache_control` value for the Anthropic API block

#### Scenario: camelCase takes precedence over snake_case in raw options
- **WHEN** a content part has a `RawProviderOption` at key `"anthropic"` with JSON containing both `"cacheControl"` and `"cache_control"` keys
- **THEN** the provider SHALL use the `cacheControl` value

#### Scenario: no cache_control in ProviderOptions
- **WHEN** a message or content part has no cache control configured in its `ProviderOptions["anthropic"]`
- **THEN** the resulting Anthropic API block SHALL NOT include a `cache_control` field

### Requirement: TTL configuration
The Anthropic provider SHALL support TTL configuration on cache_control annotations. The `type` field MUST be `"ephemeral"`. The optional `ttl` field SHALL accept values `"5m"` (5-minute) and `"1h"` (1-hour).

#### Scenario: cache_control with 5-minute TTL
- **WHEN** `cache_control` is set to `{"type": "ephemeral", "ttl": "5m"}`
- **THEN** the resulting Anthropic API block SHALL include `cache_control: {"type": "ephemeral", "ttl": "5m"}`

#### Scenario: cache_control with 1-hour TTL
- **WHEN** `cache_control` is set to `{"type": "ephemeral", "ttl": "1h"}`
- **THEN** the resulting Anthropic API block SHALL include `cache_control: {"type": "ephemeral", "ttl": "1h"}`

#### Scenario: cache_control without TTL
- **WHEN** `cache_control` is set to `{"type": "ephemeral"}` with no `ttl` field
- **THEN** the resulting Anthropic API block SHALL include `cache_control: {"type": "ephemeral"}` without a `ttl` field

### Requirement: Breakpoint limit enforcement
After filtering empty assistant text, the cache validator SHALL accept at most 4 eligible `cache_control` annotations per request across system messages, content parts, and tool definitions. It SHALL reject each excess annotation with a breakpoint-limit warning. Only wire blocks that support `cache_control` SHALL carry an accepted annotation.

#### Scenario: exactly 4 breakpoints
- **WHEN** the validator receives exactly 4 eligible `cache_control` annotations
- **THEN** it SHALL accept all 4 and SHALL NOT emit a breakpoint-limit warning

#### Scenario: more than 4 breakpoints
- **WHEN** the validator receives 6 eligible `cache_control` annotations
- **THEN** it SHALL accept the first 4 in processing order and reject the remaining 2 with breakpoint-limit warnings

#### Scenario: breakpoints counted across tools and messages
- **WHEN** 2 tool definitions and 3 retained content parts each supply an eligible `cache_control` annotation to the validator
- **THEN** the validator SHALL accept the first 4 in processing order and reject the fifth with a breakpoint-limit warning

### Requirement: Non-cacheable context handling
The Anthropic provider SHALL prevent `cache_control` from being applied to content types that Anthropic does not support caching on. When `cache_control` is set on a non-cacheable context, the annotation SHALL be dropped and a warning SHALL be emitted.

#### Scenario: cache_control on a thinking block
- **WHEN** a `ReasoningContentPart` has `ProviderOptions["anthropic"]` containing cache control
- **THEN** the resulting Anthropic API thinking block SHALL NOT include `cache_control` and a warning SHALL be emitted

#### Scenario: cache_control on a text block (cacheable)
- **WHEN** a retained `TextContentPart` has `ProviderOptions["anthropic"]` containing cache control
- **THEN** the resulting Anthropic API text block SHALL include `cache_control` (cacheable context)

### Requirement: Last-part cascade fallback
When the last content part in a message does not have its own `cache_control` annotation, the provider SHALL fall back to the message-level `cache_control` from the parent message's `ProviderOptions`. This cascade SHALL only apply to the last part in each source message, after filtering exactly empty assistant text.

#### Scenario: last part inherits message-level cache_control
- **WHEN** a `UserMessage` has `ProviderOptions["anthropic"]` containing cache control type `"ephemeral"` and its last `TextContentPart` has no cache control in its own `ProviderOptions`
- **THEN** the last text block in the Anthropic API message SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: non-last part does not inherit message-level cache_control
- **WHEN** a `UserMessage` has `ProviderOptions["anthropic"]` containing cache control and its first `TextContentPart` (not the last) has no cache control
- **THEN** the first text block SHALL NOT include `cache_control`

#### Scenario: part-level cache_control overrides message-level
- **WHEN** a `UserMessage` has message-level cache control with `ttl: "1h"` and the last part has its own cache control with `ttl: "5m"`
- **THEN** the last block SHALL use the part-level value (`ttl: "5m"`)

#### Scenario: cascade applies to assistant messages
- **WHEN** an `AssistantMessage` has message-level cache control and the last content part remaining after empty text is removed has no part-level cache control and can carry a breakpoint
- **THEN** the block converted from that part SHALL include the message-level cache control, even when client tool-use normalization changes its position
- **AND** removed text parts SHALL neither emit nor consume a breakpoint

#### Scenario: cascade applies to tool messages
- **WHEN** a `ToolMessage` has message-level cache control and the last `ToolResultContentPart` has no part-level cache control
- **THEN** the last tool_result block SHALL include the message-level cache control

### Requirement: Tool-result output cache control
For `tool_result` blocks, the provider SHALL resolve cache control from the part, then the output options, then the message options for the last part, matching upstream `convert-to-anthropic-prompt.ts`. Output options SHALL be the output's own `ProviderOptions`, or for `content` outputs without them, those of the first content entry that has any.

#### Scenario: Cache control from a content entry
- **WHEN** a tool result has a `content` output whose second text entry, the first with provider options, sets cache control type `"ephemeral"`
- **THEN** the tool_result block SHALL include `cache_control: {"type": "ephemeral"}`

#### Scenario: First entry with options has no cache control
- **WHEN** the first content entry with provider options has none for cache control and a later entry sets it
- **THEN** the tool_result block SHALL NOT include `cache_control`

#### Scenario: Output options on a JSON output
- **WHEN** a tool result has a `json` output whose `ProviderOptions` set cache control
- **THEN** the tool_result block SHALL include that cache control

#### Scenario: Precedence
- **WHEN** the part, output and message all set cache control with different TTLs
- **THEN** the tool_result block SHALL use the part's value, or the output's value when the part sets none, and SHALL consume one breakpoint

### Requirement: Streaming cache usage metrics
The Anthropic provider SHALL expose cache usage metrics through `Usage.InputTokens.CacheRead` and `Usage.InputTokens.CacheWrite`. Streaming finish usage SHALL follow the same accounting policy as non-streaming generation. `Usage.InputTokens.Total` SHALL include uncached input, cache reads and cache writes exactly once.

#### Scenario: streaming response with cache hits
- **WHEN** a streaming response includes `cache_read_input_tokens > 0` in usage data
- **THEN** the emitted `StreamPart` usage SHALL include `InputTokens.CacheRead` populated

#### Scenario: streaming response with cache writes
- **WHEN** a streaming response includes `cache_creation_input_tokens > 0` in usage data
- **THEN** the emitted `StreamPart` usage SHALL include `InputTokens.CacheWrite` populated

#### Scenario: streaming response with no cache activity
- **WHEN** the selected usage source has no cache activity
- **THEN** the emitted `StreamPart` usage SHALL report zero for both cache fields

### Requirement: Executor iteration cache accounting
When usage contains one or more `message` or `compaction` iterations and no `fallback_message`, the Anthropic provider SHALL sum uncached input, output, cache reads and cache writes from those executor iterations. Missing or null iteration cache counters SHALL contribute zero. It SHALL exclude `advisor_message` iterations and SHALL NOT add top-level usage to the iteration totals.

#### Scenario: On-demand compaction with zero top-level usage
- **WHEN** all top-level counters are zero and a `compaction` iteration has 112 input tokens, 281 output tokens and 79228 cache-read tokens
- **THEN** generation and streaming finish usage SHALL report 112 uncached input, 79228 cache reads, 79340 total input and 281 output tokens

#### Scenario: Threshold compaction replaces provisional streaming usage
- **WHEN** `message_start` reports compaction cache activity and `message_delta` reports zero top-level cache activity with `compaction` and `message` iterations
- **THEN** the finish usage SHALL sum the cache counters of both executor iterations
- **AND** the earlier provisional counters SHALL NOT be added again

#### Scenario: Server-tool loop already has complete top-level cache usage
- **WHEN** the top-level cache counters equal the sum of the executor iterations
- **THEN** the normalized cache counts SHALL remain equal to those totals

#### Scenario: Advisor usage is billed separately
- **WHEN** executor and `advisor_message` iterations both contain cache activity
- **THEN** only executor cache activity SHALL contribute to normalized usage
- **AND** `Usage.Raw` SHALL retain all iterations for separate attribution

#### Scenario: Fallback or absent executor iterations retain top-level usage
- **WHEN** any `fallback_message` iteration exists, or there are no executor iterations
- **THEN** all normalized input and output counters SHALL continue to use top-level usage

### Requirement: Unary raw usage iterations keep declared fields

Unary `Usage.Raw` and `ProviderMetadata.anthropic.usage` SHALL retain only `type`, `model`, `input_tokens`, `output_tokens`, `cache_creation_input_tokens`, `cache_read_input_tokens` and `cache_creation` for each usage iteration. They SHALL preserve iteration order, absent and null fields, the provider's `cache_creation` value and all top-level usage fields. The projection SHALL NOT change the raw response body or normalized token counts.

#### Scenario: Nested cache creation breakdown
- **WHEN** a unary response includes `cache_creation` both at the top level of usage and within an iteration
- **THEN** both raw usage views SHALL keep the top-level and per-iteration breakdowns
- **AND** the original response body SHALL keep both breakdowns

### Requirement: Iteration cache-write split in provider metadata

For each usage iteration in generate and stream results, `ProviderMetadata.anthropic.iterations` SHALL include `cacheCreation` with `ephemeral5mInputTokens` and `ephemeral1hInputTokens` from the iteration's `cache_creation` object when at least one counter is nonzero. A counter SHALL be included only when present and non-null. The provider SHALL omit `cacheCreation` when the breakdown is missing, null, not an object, all zero, or has a counter that is not a non-negative safe integer. The split SHALL NOT change `cacheCreationInputTokens` or normalized token counts.

#### Scenario: Advisor one-hour cache write
- **WHEN** an `advisor_message` iteration reports `cache_creation` with `ephemeral_5m_input_tokens` 0 and `ephemeral_1h_input_tokens` 11802
- **THEN** its metadata iteration SHALL contain `cacheCreation` with `ephemeral5mInputTokens` 0 and `ephemeral1hInputTokens` 11802
- **AND** the normalized executor usage SHALL be unchanged

#### Scenario: Unusable breakdown
- **WHEN** an iteration's `cache_creation` is all zero, null, or contains a string, negative or fractional counter
- **THEN** its metadata iteration SHALL NOT contain `cacheCreation`

### Requirement: Exact ignored cache annotation diagnostics
The Anthropic cache validator SHALL report upstream-compatible warning features and details for ignored annotations while preserving accepted request cache markers.

#### Scenario: Non-cacheable reasoning
- **WHEN** a thinking or redacted thinking block has a cache annotation
- **THEN** the warning feature SHALL be `cache_control on non-cacheable context`
- **AND** its details SHALL be `cache_control cannot be set on thinking block. It will be ignored.` or `cache_control cannot be set on redacted thinking block. It will be ignored.` respectively
- **AND** that annotation SHALL NOT consume a breakpoint

#### Scenario: Excess eligible annotations
- **WHEN** the fifth or later eligible annotation is encountered across tools, system messages, messages or tool results
- **THEN** its feature SHALL be `cacheControl breakpoint limit`
- **AND** its details SHALL be `Maximum 4 cache breakpoints exceeded (found N). This breakpoint will be ignored.` with N counting every eligible attempt
- **AND** only the first four eligible annotations SHALL remain in the request
