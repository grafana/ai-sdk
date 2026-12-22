# anthropic-prompt-conversion Specification

## Purpose

Provider-side conversion semantics from the V4 `provider.Message` /
`provider.ContentPart` shape to Anthropic's Messages API request shape.
Captures the rules that govern message grouping (consecutive `user`/`tool`
merge into one Anthropic user block, consecutive `assistant` merge into one
Anthropic assistant block, consecutive `system` merge into the prompt-level
`system` array), per-role part dispatch (which `ContentPartType` is valid in
which role), and the per-source-message cache-control cascade across merged
blocks. This capability codifies the upstream `convertToAnthropicPrompt` +
`groupIntoBlocks` contract for the Go port.

## Requirements

### Requirement: Consecutive user and tool messages merge into one Anthropic user block

Consecutive `provider.Message` entries with `RoleUser` or `RoleTool` SHALL serialize as one Anthropic user message, concatenating every source part in order. A tool message SHALL append to the active user block or open one if needed, not start a new block mid-run. This SHALL match upstream `groupIntoBlocks` (`packages/anthropic/src/convert-to-anthropic-prompt.ts:1129`).

#### Scenario: Adjacent RoleUser then RoleTool merge into one user message
- **WHEN** the prompt is `[RoleUser([text("hi")]), RoleTool([tool_result(call_1, "out")])]`
- **THEN** the resulting Anthropic API request SHALL contain exactly one `BetaMessageParam` with `Role: "user"` whose content is `[OfText{Text: "hi"}, OfToolResult{ToolUseID: "call_1", ...}]` in that order

#### Scenario: Adjacent RoleAssistant then RoleTool then RoleUser produces one assistant message followed by one merged user message
- **WHEN** the prompt is `[RoleAssistant([tool_call(call_1)]), RoleTool([tool_result(call_1, "out")]), RoleUser([text("ok"))]]`
- **THEN** the resulting request SHALL contain exactly two `BetaMessageParam` entries: an assistant message carrying the tool_use, then a single user message whose content is `[OfToolResult{ToolUseID: "call_1", ...}, OfText{Text: "ok"}]` in that order

#### Scenario: Standalone RoleTool produces one user message
- **WHEN** the prompt is `[RoleTool([tool_result(call_1, "out")])]`
- **THEN** the resulting request SHALL contain exactly one `BetaMessageParam` with `Role: "user"` whose single content block is `OfToolResult{ToolUseID: "call_1", ...}`

#### Scenario: Three consecutive same-role tool messages merge into one user message
- **WHEN** the prompt is `[RoleTool([tool_result(c1, "r1")]), RoleTool([tool_result(c2, "r2")]), RoleTool([tool_result(c3, "r3")])]`
- **THEN** the resulting request SHALL contain exactly one `BetaMessageParam` with `Role: "user"` and three tool_result blocks in `[c1, c2, c3]` order

### Requirement: User-role messages accept tool_result content parts

The Anthropic provider SHALL convert `provider.ContentPart` entries of `Type == ContentPartTypeToolResult` to Anthropic API `tool_result` blocks when they appear inside a `RoleUser` provider message. The resulting block SHALL be identical to what the same `ContentPart` produces when it appears inside a `RoleTool` provider message. Tool-result parts SHALL NOT be silently dropped from `RoleUser` messages.

#### Scenario: Mixed tool_result and text in one user message preserves both blocks in order
- **WHEN** a single `RoleUser` provider message has `Content == [tool_result(call_1, "out"), text("then text")]`
- **THEN** the resulting Anthropic user message's content SHALL be `[OfToolResult{ToolUseID: "call_1", ...}, OfText{Text: "then text"}]` in that order — neither block dropped, neither reordered

#### Scenario: Tool_result-only user message is identical to standalone tool message
- **WHEN** the prompt is `[RoleUser([tool_result(call_1, "out")])]` and separately `[RoleTool([tool_result(call_1, "out")])]`
- **THEN** the resulting Anthropic API request `Messages` SHALL be byte-identical between the two cases

#### Scenario: Tool_result matching a hosted-MCP tool use inside a user message stays a tool_result
- **WHEN** the prompt contains an assistant `mcp_tool_use` for `toolCallID = mcp-1` followed by a `RoleUser` with content `[tool_result(mcp-1, ...)]`
- **THEN** the resulting Anthropic user message SHALL contain `OfToolResult{ToolUseID: "mcp-1", ...}` (not an `OfMCPToolResult`), matching upstream, whose user block never emits `mcp_tool_result`

### Requirement: Tool approval responses inside user-role messages are skipped silently

The Anthropic provider SHALL skip `ContentPartTypeToolApprovalResponse` parts in `RoleUser` messages without emitting content blocks or warnings, matching upstream's user-block skip. Approval responses in `RoleTool` messages SHALL retain their warning-and-drop behavior; only the `RoleUser` case is changed.

#### Scenario: Approval response inside a user message with text yields only the text block
- **WHEN** a `RoleUser` provider message has `Content == [tool_approval_response("a1", true), text("hello")]`
- **THEN** the resulting Anthropic user message's content SHALL be `[OfText{Text: "hello"}]` — the approval response SHALL produce no block and SHALL NOT add a warning to the request

### Requirement: Cache-control cascade is keyed off source provider message, not merged Anthropic block

For merged Anthropic user or assistant blocks, each source `provider.Message`'s `ProviderOptions["anthropic"].cache_control` SHALL cascade only to the last part of that source message's `Content`, after filtering empty assistant text, not the merged block's last part. Each source SHALL consume the breakpoint budget only for its eligible annotations. An assistant source left empty by filtering SHALL consume no breakpoint.

#### Scenario: Per-source-message message-level cascade survives the merge
- **WHEN** the prompt is `[RoleTool([tool_result(call_1, "r1")] with msgOpts cache_control=ephemeral), RoleUser([text("hello")] with no opts)]`
- **THEN** the resulting Anthropic user message's *first* content block (the tool_result) SHALL carry `cache_control: ephemeral`, and the *second* block (the text) SHALL NOT carry `cache_control`

#### Scenario: Two source messages with cache_control each produce their own breakpoint
- **WHEN** the prompt is `[RoleTool([tool_result(call_1, "r1")] with msgOpts cache_control=ephemeral), RoleUser([text("hello")] with msgOpts cache_control=ephemeral)]`
- **THEN** both content blocks in the merged Anthropic user message SHALL carry `cache_control: ephemeral`, and the cache-breakpoint count SHALL be 2

#### Scenario: Part-level cache_control on a non-last part survives unchanged after merge
- **WHEN** a `RoleUser` provider message has `Content == [text("a") with partOpts cache_control=ephemeral, tool_result(call_1, "r1") with no opts]` and is followed by a `RoleTool` provider message with no opts
- **THEN** the merged Anthropic user message's first text block SHALL carry `cache_control: ephemeral`; the tool_result block SHALL NOT carry one (it was non-last in its source message and the source had no message-level cascade)

### Requirement: Consecutive assistant messages merge into one Anthropic assistant block

The Anthropic provider SHALL group consecutive `provider.Message` entries with `Role == provider.RoleAssistant` into a single Anthropic API assistant message. Its `content` SHALL concatenate every source message's converted blocks in order, subject to client tool-use normalization. The cache-control cascade and tool-call dispatch in `convertAssistantContent` SHALL apply per source message. Hosted-MCP tool-use tracking SHALL span the merged block only, as specified by mcp-server-tools.

#### Scenario: Two consecutive assistant messages merge into one
- **WHEN** the prompt is `[RoleAssistant([text("hi")]), RoleAssistant([tool_call("c1", "search", {})])]`
- **THEN** the resulting request SHALL contain exactly one `BetaMessageParam` with `Role: "assistant"` whose content is `[OfText{Text: "hi"}, OfToolUse{ID: "c1", Name: "search", ...}]` in that order

#### Scenario: Hosted-MCP result in a later source message of the same block
- **WHEN** the prompt is `[RoleAssistant([mcp_tool_call(mcp-1)]), RoleAssistant([tool_result(mcp-1, json)])]`
- **THEN** the merged assistant message SHALL contain `OfMCPToolUse{ID: "mcp-1"}` followed by `OfMCPToolResult{ToolUseID: "mcp-1"}`

### Requirement: Client tool-use blocks move to the end of each reasoning segment

For direct and Vertex generate and stream requests, the provider SHALL stably move client `tool_use` blocks after the other blocks of each merged assistant segment, matching upstream `moveToolUseBlocksToEnd`. `thinking`, `redacted_thinking` and `fallback` blocks SHALL bound segments and keep their positions. Server and MCP blocks SHALL stay in the non-client partition. Blocks SHALL keep cache control and signatures; the prompt SHALL NOT be mutated.

#### Scenario: Calls move after text within each fallback-bounded segment
- **WHEN** a grouped assistant block converts to `[tool_use(a), text(x), fallback, tool_use(b), text(y)]`
- **THEN** the request content SHALL be `[text(x), tool_use(a), fallback, text(y), tool_use(b)]`

#### Scenario: Normalization spans consecutive assistant messages
- **WHEN** the prompt is `[RoleAssistant([tool_call(a), text(x)]), RoleAssistant([tool_call(b), text(y)])]`
- **THEN** the merged assistant content SHALL be `[text(x), text(y), tool_use(a), tool_use(b)]`

#### Scenario: Calls do not cross thinking boundaries
- **WHEN** the assistant content is `[thinking(sig-1), tool_call(a), thinking(sig-2), tool_call(b)]`
- **THEN** the request content SHALL keep that order and both signatures

#### Scenario: Server and MCP blocks stay before client calls
- **WHEN** a segment contains `[tool_use(a), mcp_tool_use(m)]` or `[text(x), tool_use(a), server_tool_use(s), web_search_tool_result(s)]`
- **THEN** the client `tool_use(a)` SHALL move after the MCP or server blocks, which keep their relative order

### Requirement: Final assistant prefill text is trimmed

The Anthropic provider SHALL omit exactly empty assistant text before deciding each source message's last part for caching and prefill. It SHALL apply ECMAScript `String.prototype.trim()` only when ordinary text is the last retained part of the last source message in the final prompt block. All other retained text SHALL keep its whitespace. Compaction follows its separate contract.

#### Scenario: Metadata-only text does not block prefill trimming
- **WHEN** the final assistant message contains `[text("Answer  "), text("")]` and the empty part carries provider options
- **THEN** the request SHALL emit only the `"Answer"` text block for that source message

#### Scenario: Final assistant text trims spaces and newlines
- **WHEN** the prompt ends with `RoleAssistant([text("Final prefill  \n")])`
- **THEN** the resulting Anthropic assistant message SHALL contain `OfText{Text: "Final prefill"}`

#### Scenario: Earlier assistant text preserves whitespace
- **WHEN** an assistant text part containing `"Earlier text  \n"` is followed by another prompt block or by another text part in the final assistant message
- **THEN** that earlier text SHALL remain exactly `"Earlier text  \n"` in the Anthropic request

#### Scenario: Text before a final non-text part preserves whitespace
- **WHEN** the final assistant message has content `[text("Calling tool  \n"), tool_call("c1", "search", {})]`
- **THEN** the resulting text block SHALL remain `OfText{Text: "Calling tool  \n"}`

#### Scenario: ECMAScript whitespace semantics are preserved
- **WHEN** the final ordinary assistant text is surrounded by U+FEFF byte order marks
- **THEN** the resulting text SHALL omit those marks, matching JavaScript `trim()`
- **AND WHEN** it is surrounded by U+0085 next-line characters
- **THEN** those characters SHALL remain, because JavaScript `trim()` does not remove them

### Requirement: Assistant compaction text round-trips without trimming

Assistant text with `ProviderOptions["anthropic"].type == "compaction"` SHALL serialize as `compaction`, not `text`, preserving bytes even in the final assistant block. Empty compaction parts SHALL be omitted, and assistant messages left without content SHALL also be omitted. Part-level and message-level cache control SHALL follow ordinary assistant-text rules. A string signature SHALL be preserved on retained compaction and activate the September compaction beta.

#### Scenario: Final compaction content preserves whitespace and block type
- **WHEN** the prompt ends with an assistant text part containing `"Compaction summary  \n"` and Anthropic provider option `type == "compaction"`
- **THEN** the resulting content block SHALL be `{type: "compaction", content: "Compaction summary  \n"}`

#### Scenario: Empty compaction does not produce an invalid block or message
- **WHEN** an assistant message contains only an empty compaction part
- **THEN** neither the compaction block nor the empty assistant message is sent to Anthropic
- **AND** an empty compaction part alongside ordinary text is omitted without dropping that text

#### Scenario: Signed continuation preserves authenticated content
- **WHEN** retained assistant compaction history carries a string signature
- **THEN** the native compaction block SHALL carry the exact content and signature, including a present empty string
- **AND** the native request SHALL carry `compact-2026-09-04` once even without a new on-demand compaction option

#### Scenario: Unsigned continuation remains legacy compaction
- **WHEN** a retained compaction part has an absent, null or non-string signature
- **THEN** the native compaction block SHALL omit the signature and SHALL NOT activate `compact-2026-09-04` on its own

#### Scenario: Case variants are not compaction replay metadata
- **WHEN** assistant text options contain case variants such as `Type` or `Signature`
- **THEN** those keys SHALL NOT supply or override the lowercase `type` and `signature` keys for compaction replay

### Requirement: System messages continue to flow into p.System

Initial system blocks SHALL use the top-level system prompt. Without `midConversationSystemMessages: true`, the first later system block without tool changes SHALL also be hoisted if no system block was already set. With the option true, later system blocks SHALL remain in conversation order and activate `mid-conversation-system-2026-04-07`. Each source message's cache control SHALL apply to its own text block. This placement rule applies to direct, Vertex and Foundry conversion.

#### Scenario: System message produces a system block, not a user message
- **WHEN** the prompt is `[RoleSystem("you are helpful"), RoleUser([text("hi")])]`
- **THEN** the resulting request SHALL have one entry in `System` with `Text == "you are helpful"` and exactly one `BetaMessageParam` with `Role: "user"`

#### Scenario: Two consecutive system messages each emit a system block
- **WHEN** the prompt is `[RoleSystem("a"), RoleSystem("b"), RoleUser([text("hi")])]`
- **THEN** the resulting request SHALL have two entries in `System` (`Text == "a"` then `Text == "b"`), and exactly one `BetaMessageParam` with `Role: "user"`

#### Scenario: Late system remains hoisted by default
- **WHEN** a user message is followed by the first system message with cache control and the option is absent or false
- **THEN** that system message SHALL become the top-level system prompt with its cache control
- **AND** its placement SHALL NOT add the mid-conversation system beta

#### Scenario: Opt-in keeps a late system message in order
- **WHEN** a user or assistant message is followed by a system message and `midConversationSystemMessages` is true
- **THEN** the system message SHALL remain in the messages array with its cache control and the mid-conversation system beta

#### Scenario: Opt-in does not move an initial system block
- **WHEN** the prompt begins with a system block and `midConversationSystemMessages` is true
- **THEN** the block SHALL still be the top-level system prompt

### Requirement: Client tool-use input normalization from assistant history

For a client `tool_use` block, the Anthropic provider SHALL parse a string-valued input once and send the parsed input only if it is a JSON object accepted by the registered upstream parser. It SHALL wrap the original string as `rawInvalidInput` if parsing fails or produces a non-object value. Inputs already supplied as objects SHALL be unchanged.

#### Scenario: History contains serialized object input
- **WHEN** a client tool call has the input string `{"city":"Berlin"}`
- **THEN** the request SHALL contain a `tool_use` block whose `input` is the object `{"city":"Berlin"}`

#### Scenario: Structured replay uses Go JSON value handling
- **WHEN** accepted input text decodes to an object
- **THEN** the provider SHALL serialize it without rounding JSON numbers through a floating-point type, keep the last value for duplicate members, and use ordinary Go JSON decoding for Unicode (unpaired surrogate escapes become U+FFFD)

#### Scenario: History contains malformed or non-object input text
- **WHEN** the call has input text that is malformed, rejected by the parser, or parses to an array, scalar, or null
- **THEN** the block's input SHALL be an object with `rawInvalidInput` set to the original string

### Requirement: Single shared helper builds Anthropic tool_result blocks

`convertUserContent` and `convertToolContent` SHALL share one helper for `ContentPartTypeToolResult`, producing `OfToolResult` through `serializeToolOutput` for both `RoleUser` and `RoleTool` parts, with the tool-result cache-control cascade from anthropic-prompt-caching. The helper SHALL NOT produce `OfMCPToolResult`.

#### Scenario: Same tool_result produces same block from RoleUser and RoleTool inputs
- **WHEN** an identical `tool_result(call_1, output)` part is converted via `convertUserContent` and via `convertToolContent`
- **THEN** the resulting Anthropic API content block SHALL be byte-identical (same `ToolUseID`, same `Content`, same `IsError`, same `CacheControl`)

#### Scenario: Hosted-MCP IDs do not change user-block routing
- **WHEN** the prompt contains a prior assistant `mcp_tool_use(call_1)` and a tool_result for `call_1` appears inside either a `RoleUser` or a `RoleTool` provider message
- **THEN** in both cases the resulting Anthropic block SHALL be `OfToolResult` (not `OfMCPToolResult`)

### Requirement: Tool-result file entries

On the `tool_result` path, the Anthropic provider SHALL convert a URL file entry to an image block for `image/*` and a URL document block otherwise. Inline data SHALL become a base64 image for `image/*` or a base64 PDF document for `application/pdf`, adding the `pdfs-2024-09-25` beta. Every other file entry that is not a provider reference SHALL be omitted with the `other` warning that upstream `convert-to-anthropic-prompt.ts` emits.

#### Scenario: Unsupported inline media type
- **WHEN** a tool result's content contains a file entry with inline data and media type `application/zip`
- **THEN** the entry SHALL be omitted and the result SHALL carry the warning `unsupported tool content part type: file with media type: application/zip`

#### Scenario: Reference or text data
- **WHEN** a tool result's content contains a file entry with inline text data
- **THEN** the entry SHALL be omitted and the result SHALL carry the warning `unsupported tool content part type: file with data type: text`
- **AND** a file entry with reference data SHALL instead follow "Tool-result file references" and SHALL NOT produce the warning `unsupported tool content part type: file with data type: reference`

#### Scenario: Non-image URL
- **WHEN** a tool result's content contains a `text/plain` file entry with URL data
- **THEN** the native tool_result content SHALL contain a document block with a `url` source and no warning

### Requirement: Wire-format and public API are unchanged

The `provider.LanguageModel` interface, the `BuildParams` signature, and the SSE chunk types emitted by the orchestration layer SHALL remain unchanged. Apart from the prompt-conversion behaviors specified above, Anthropic request serialization SHALL remain byte-identical for unaffected prompts.

#### Scenario: Unaffected prompts produce identical wire requests
- **WHEN** a prompt does not exercise grouping, tool-result-in-user-message conversion, assistant empty-text filtering, final assistant prefill whitespace normalization, assistant compaction serialization, client tool-use normalization, tool-result file references, system tool-change cache control, or explicit mid-conversation system placement
- **THEN** the resulting Anthropic API request body SHALL be byte-identical to the pre-change output for the same input

### Requirement: Tool-result file references

On the `tool_result` path, a file entry with reference data SHALL use the reference's `anthropic` ID, matched exactly, as a `file` source: an image block for `image/*` and a document block for every other media type, at the entry's position and without a warning. It SHALL add the `files-api-2025-04-14` beta once per request. A reference without an `anthropic` ID SHALL fail request conversion, as on the user-content path.

#### Scenario: Referenced image
- **WHEN** a tool result's content contains an `image/png` file entry with reference data `{"anthropic": "file_img"}`
- **THEN** the native tool_result content SHALL contain `{type: "image", source: {type: "file", file_id: "file_img"}}` at that position with no warning
- **AND** the request SHALL carry the `files-api-2025-04-14` beta

#### Scenario: Referenced non-image file
- **WHEN** a tool result's content contains a file entry with reference data `{"anthropic": "file_doc"}` and media type `application/pdf`, `text/plain` or `application/zip`
- **THEN** the native tool_result content SHALL contain `{type: "document", source: {type: "file", file_id: "file_doc"}}` at that position with no warning and no `pdfs-2024-09-25` beta
- **AND** the request SHALL carry the `files-api-2025-04-14` beta

#### Scenario: Empty referenced ID
- **WHEN** a tool result's content contains file entries with reference data `{"anthropic": ""}` and media types `image/png` and `application/pdf`
- **THEN** the native tool_result content SHALL contain `{type: "image", source: {type: "file", file_id: ""}}` for the `image/png` entry and `{type: "document", source: {type: "file", file_id: ""}}` for the `application/pdf` entry
- **AND** the request SHALL carry the `files-api-2025-04-14` beta

#### Scenario: Reference without an anthropic ID
- **WHEN** a tool result's content contains a file entry whose structurally valid reference has no `anthropic` key, such as `{"openai": "file-123"}`, `{"Anthropic": "file-123"}` or `{}`
- **THEN** request conversion SHALL fail with `anthropic: no provider reference found for provider anthropic; available providers: ` followed by the sorted reference keys, and no provider request SHALL be sent

#### Scenario: Files API beta is sent once
- **WHEN** a request contains referenced files in a user message and in several tool results, and the caller also requests `files-api-2025-04-14`
- **THEN** unary and streaming requests sent by the direct provider and with the shared Vertex conversion capabilities SHALL each carry `files-api-2025-04-14` exactly once in the `anthropic-beta` header tokens

#### Scenario: Mixed entries keep order
- **WHEN** a tool result's content contains, in this order, text, inline `application/zip` data, a referenced file, inline text data, a URL document, a URL image, a base64 image and a bytes `application/pdf` entry
- **THEN** the native tool_result content SHALL contain the text, the referenced `file` block, the URL document, the URL image, the base64 image and the base64 PDF document in that order, and only the zip entry and the text-data entry SHALL produce warnings
- **AND** the request SHALL carry both the `files-api-2025-04-14` and `pdfs-2024-09-25` betas
- **AND** the caller's prompt values SHALL be unchanged after conversion

### Requirement: Cache control on tool-reference-only system messages

A supported system message containing only tool-reference changes SHALL apply its cache control to its last change, consuming one breakpoint for that source message. Earlier changes SHALL have no message-level cache marker. A text-bearing system message SHALL retain its cache control on its text block only. Vertex's ignored tool changes SHALL NOT acquire a marker or consume a breakpoint.

#### Scenario: Last removal carries the cache breakpoint
- **WHEN** a textless system message carries an addition followed by a removal and ephemeral cache control
- **THEN** only the removal SHALL carry the message's cache_control

#### Scenario: Last addition carries the cache breakpoint
- **WHEN** a textless system message carries a removal followed by an addition and cache control with a TTL
- **THEN** only the addition SHALL carry the cache_control including its TTL

#### Scenario: Text keeps its existing cache breakpoint
- **WHEN** a system message contains text, tool changes and cache control
- **THEN** only its text block SHALL carry that cache_control

#### Scenario: Consecutive source messages keep separate markers
- **WHEN** two consecutive textless system messages each have tool changes and cache control
- **THEN** the final change from each source message SHALL carry its own marker

#### Scenario: Breakpoint limit includes tool changes
- **WHEN** a textless tool-change system message follows four accepted cache breakpoints
- **THEN** its marker SHALL be omitted with the existing cache-limit warning

#### Scenario: Unsupported Vertex changes consume no marker
- **WHEN** Vertex conversion ignores a textless system message's tool changes
- **THEN** that message SHALL produce no system content or cache marker and SHALL preserve the existing unsupported-feature warning
