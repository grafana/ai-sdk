## Purpose

Define Anthropic MCP server configuration, streamed and non-streamed MCP tool behavior, and prompt round-tripping requirements.

## Requirements

### Requirement: MCP server configuration via provider options

`AnthropicOptions.MCPServers` SHALL accept name and URL strings, an optional authorization token (`*string`), and optional tool configuration with `Enabled` (`*bool`) and `AllowedTools` (`[]string`). `applyProviderOptions` SHALL map these entries to `BetaMessageNewParams.MCPServers`, omit absent members, and retain MCP beta selection. The outgoing configuration SHALL use that mapping unless a restricted choice is widened as specified below.

#### Scenario: Single MCP server with all fields
- **WHEN** `AnthropicOptions` contains one `MCPServer` with `Name: "my-server"`, `URL: "https://mcp.example.com"`, `AuthorizationToken` pointing to `"token123"`, and `ToolConfiguration` with `Enabled` pointing to true and `AllowedTools: ["tool_a", "tool_b"]`
- **THEN** `applyProviderOptions()` sets `p.MCPServers` to a single `BetaRequestMCPServerURLDefinitionParam` with the same name, URL, token, enabled flag and allowed tools

#### Scenario: Multiple MCP servers
- **WHEN** `AnthropicOptions` contains two MCP server entries
- **THEN** `applyProviderOptions()` sets `p.MCPServers` to two entries in order

#### Scenario: MCP server with minimal fields
- **WHEN** `AnthropicOptions` contains one `MCPServer` with only `Name` and `URL` and no restricted tool choice is widened
- **THEN** the optional authorization token and tool configuration SHALL be omitted from the native request

#### Scenario: No MCP servers configured
- **WHEN** `AnthropicOptions` has no `MCPServers` (nil or empty)
- **THEN** `applyProviderOptions()` SHALL NOT set `p.MCPServers` or inject the MCP beta header

#### Scenario: Allowed tools without enabled
- **WHEN** a server sets `ToolConfiguration.AllowedTools` to a non-nil empty or populated slice but leaves `Enabled` nil, and no restricted tool choice is widened
- **THEN** the native request SHALL preserve the array and omit `tool_configuration.enabled`, rather than silently disabling the server

#### Scenario: Explicit disabled flag
- **WHEN** `ToolConfiguration.Enabled` points to false
- **THEN** the native request SHALL contain `tool_configuration.enabled: false`, distinct from omission

#### Scenario: Explicit empty token
- **WHEN** `AuthorizationToken` points to the empty string
- **THEN** the native request SHALL retain `authorization_token: ""`, distinct from omission

### Requirement: MCP tool availability when a restricted choice is widened

For generation and streaming, the provider SHALL set `tool_configuration.enabled: false` on every MCP server only when a named choice is sent as `auto` or a JSON response tool replaces a named or `none` choice. The override SHALL preserve all other fields, including omitted versus empty `allowed_tools`, server order, and MCP beta selection. It SHALL NOT mutate caller options.

#### Scenario: Named choice falls back to auto

- **WHEN** a model or manual thinking configuration rejects a named tool choice and the request falls back to `auto`
- **THEN** every MCP server SHALL have `enabled: false`, even if the caller omitted `tool_configuration` or explicitly enabled the connector

#### Scenario: JSON response tool replaces a restricted choice

- **WHEN** an automatic or explicit JSON-tool fallback replaces a named or `none` choice
- **THEN** every MCP server SHALL have `enabled: false`, with its original `allowed_tools` preserved

#### Scenario: No widening of a restricted choice

- **WHEN** the caller leaves the choice unset, uses `auto` or `required`, or the provider still enforces the caller's named or `none` choice (including with native structured output)
- **THEN** the request SHALL preserve each connector's configured enabled state and allowlist, including absent fields

### Requirement: MCP beta header auto-injection

The Anthropic provider SHALL automatically inject the `mcp-client-2025-04-04` beta header when MCP servers are configured. The header SHALL be added via the existing `appendBetaUnique()` mechanism to avoid duplicates.

#### Scenario: Beta header injected when MCP servers present

- **WHEN** `AnthropicOptions` contains at least one `MCPServer` entry
- **THEN** `applyProviderOptions()` appends `"mcp-client-2025-04-04"` to `p.Betas`

#### Scenario: Beta header not duplicated

- **WHEN** `AnthropicOptions` contains MCP servers AND `AnthropicBeta` already includes `"mcp-client-2025-04-04"`
- **THEN** `applyProviderOptions()` does NOT add a duplicate entry

### Requirement: mcp_tool_use streaming

At content_block_start, mcp_tool_use SHALL emit PartToolCall directly with ProviderExecuted:true, Dynamic:true, call ID/name/serialized input and metadata {"anthropic":{"type":"mcp-tool-use","serverName":"<server_name>"}}. It SHALL be tracked in mcpToolCalls, NOT blockState; no PartToolInputStart/delta/end SHALL be emitted.

#### Scenario: MCP tool use in streaming response

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_use"`, `id: "tc_123"`, `name: "get_weather"`, `server_name: "weather-server"`, and `input: {"city": "London"}`
- **THEN** the adapter emits a `PartToolCall` with `ToolCallID: "tc_123"`, `ToolName: "get_weather"`, `Input: "{\"city\":\"London\"}"`, `ProviderExecuted: true`, `Dynamic: true`, and `ProviderMetadata: {"anthropic": {"type": "mcp-tool-use", "serverName": "weather-server"}}`
- **AND** the adapter stores the tool call info in `mcpToolCalls["tc_123"]`

#### Scenario: MCP tool use does not emit start/delta/end

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_use"`
- **THEN** no `PartToolInputStart`, `PartToolInputDelta`, or `PartToolInputEnd` events are emitted
- **AND** subsequent `input_json_delta` or `content_block_stop` events for that block index are ignored (block not in `blockState`)

### Requirement: mcp_tool_result streaming

At content_block_start, mcp_tool_result SHALL emit PartToolResult with Dynamic:true, ToolCallID from tool_use_id, toolName/providerMetadata from mcpToolCalls, isError, and exact API content JSON bytes from SDK RawJSON(), NOT re-marshaled union structs. The block SHALL NOT enter blockState.

#### Scenario: MCP tool result in streaming response

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_result"`, `tool_use_id: "tc_123"`, `is_error: false`, and `content: [{"type": "text", "text": "Result data"}]`
- **AND** `mcpToolCalls["tc_123"]` contains `ToolName: "get_weather"` and `ProviderMetadata` with `serverName: "weather-server"`
- **THEN** the adapter emits a `PartToolResult` with `ToolCallID: "tc_123"`, `ToolName: "get_weather"`, `Dynamic: true`, `ProviderMetadata` from the tracked tool call, and `Result` containing the raw JSON bytes `[{"type":"text","text":"Result data"}]`

#### Scenario: MCP tool result content preserves wire format

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_result"` and `content` is an array of text blocks
- **THEN** the `Result` field SHALL contain the exact JSON as received from the Anthropic API, not a re-serialization of the SDK's union type
- **AND** the JSON SHALL NOT contain SDK internal fields such as `OfBetaMCPToolResultBlockContent` or `OfString`

#### Scenario: MCP tool result with string content preserves wire format

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_result"` and `content` is a plain string `"some result"`
- **THEN** the `Result` field SHALL contain the raw JSON string `"some result"`, not `{"OfString":"some result","OfBetaMCPToolResultBlockContent":null}`

#### Scenario: MCP tool result with error

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_result"`, `tool_use_id: "tc_456"`, `is_error: true`, and `content: "Tool execution failed"`
- **AND** `mcpToolCalls["tc_456"]` contains the originating tool call info
- **THEN** the adapter emits a `PartToolResult` with `IsError: true`, `Dynamic: true`, and the error content as raw JSON in `Result`

#### Scenario: MCP tool result with no matching tool call

- **WHEN** a `content_block_start` event arrives with type `"mcp_tool_result"` and `tool_use_id` is NOT in the `mcpToolCalls` map
- **THEN** the adapter emits a `PartToolResult` with an empty `ToolName` and no `ProviderMetadata`, using the available fields from the block

### Requirement: mcp_tool_use non-streaming

The Anthropic response converter SHALL handle `mcp_tool_use` content blocks in non-streaming responses by producing a `GenerateContentPart` with `Type: "tool-call"`, `ProviderExecuted: true`, `Dynamic: true`, and `ProviderMetadata` containing `{"anthropic": {"type": "mcp-tool-use", "serverName": "<server_name>"}}`. The tool call SHALL be tracked in a local `mcpToolCalls` map.

#### Scenario: MCP tool use in non-streaming response

- **WHEN** `convertResponse()` encounters a content block with type `"mcp_tool_use"`, `id: "tc_789"`, `name: "search_docs"`, `server_name: "docs-server"`, and `input: {"query": "hello"}`
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-call"`, `ToolCallID: "tc_789"`, `ToolName: "search_docs"`, `Input` containing the serialized input, `ProviderExecuted: true`, `Dynamic: true`, and `ProviderMetadata: {"anthropic": {"type": "mcp-tool-use", "serverName": "docs-server"}}`
- **AND** the tool call is stored in `mcpToolCalls["tc_789"]`

### Requirement: mcp_tool_result non-streaming

The Anthropic response converter SHALL handle `mcp_tool_result` content blocks in non-streaming responses by producing a `GenerateContentPart` with `Type: "tool-result"`, `Dynamic: true`, and metadata looked up from the `mcpToolCalls` map. The content MUST be stored using the raw JSON bytes from the SDK's `RawJSON()` method, not by re-marshaling the SDK's union struct.

#### Scenario: MCP tool result in non-streaming response

- **WHEN** `convertResponse()` encounters a content block with type `"mcp_tool_result"`, `tool_use_id: "tc_789"`, `is_error: false`, and `content: [{"type": "text", "text": "Result data"}]`
- **AND** `mcpToolCalls["tc_789"]` contains the originating tool call info
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-result"`, `ToolCallID: "tc_789"`, `ToolName` from the tracked tool call, `Dynamic: true`, `ProviderMetadata` from the tracked tool call, and `Result` containing the raw JSON bytes `[{"type":"text","text":"Result data"}]`

#### Scenario: MCP tool result content preserves wire format in non-streaming

- **WHEN** `convertResponse()` encounters a content block with type `"mcp_tool_result"`
- **THEN** the `Result` field SHALL contain the exact JSON as received from the Anthropic API
- **AND** the JSON SHALL NOT contain SDK internal fields such as `OfBetaMCPToolResultBlockContent` or `OfString`

#### Scenario: MCP tool result with error in non-streaming

- **WHEN** `convertResponse()` encounters a content block with type `"mcp_tool_result"` and `is_error: true`
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-result"`, `IsError: true`, `Dynamic: true`, and the error content as raw JSON in `Result`

### Requirement: MCP tool call round-trip in prompt conversion

The Anthropic request builder SHALL emit `ToolCallContentPart` entries whose options contain `anthropic.type == "mcp-tool-use"` as `BetaMCPToolUseBlockParam`. Matching upstream `convert-to-anthropic-prompt.ts`, it SHALL track their IDs within one merged assistant block, including when a missing server name omits the tool use, and emit a matching result in that block as `BetaRequestMCPToolResultBlockParam`. Other results SHALL follow ordinary routing.

#### Scenario: MCP tool call in assistant message

- **WHEN** `convertAssistantContent()` encounters a `ToolCallContentPart` with `ProviderOptions` containing `{"anthropic": {"type": "mcp-tool-use", "serverName": "my-server"}}`
- **THEN** it emits a `BetaContentBlockParamUnion` with `OfMCPToolUse` set, containing the tool call ID, name, input, and server name
- **AND** the tool call ID is added to the assistant block's `mcpToolUseIDs` set

#### Scenario: MCP tool result in the same assistant block

- **WHEN** an assistant block contains an MCP tool call and a later `ToolResultContentPart` with the same `ToolCallID` and a `json` or `error-json` output
- **THEN** it emits `OfMCPToolResult` with the tool use ID, `is_error` true only for `error-json`, and the output value passed through unchanged as `content`

#### Scenario: MCP tool result with a non-JSON output

- **WHEN** the matching assistant-block result has a `text`, `error-text`, `execution-denied` or `content` output
- **THEN** the result SHALL be omitted with the `other` warning `provider executed tool result output type <type> for tool <toolName> is not supported`
- **AND** Go SHALL NOT add upstream's follow-on `provider executed tool result for tool <toolName> is not supported` warning after a converted MCP result, per the `anthropic-mcp-result-fallthrough-warning` deviation

#### Scenario: MCP tool result in a tool message

- **WHEN** `convertToolContent()` encounters a `ToolResultContentPart` whose `ToolCallID` matches an earlier MCP tool call
- **THEN** it emits a regular `BetaToolResultBlockParam` that carries the serialized output

#### Scenario: MCP tool result in a later assistant block

- **WHEN** an assistant block contains a result whose `ToolCallID` matches an MCP tool call from an earlier assistant block
- **THEN** the result SHALL be routed by tool name, and an unknown provider-executed tool SHALL be omitted with the `other` warning `provider executed tool result for tool <toolName> is not supported`

#### Scenario: Regular tool call not converted to MCP

- **WHEN** `convertAssistantContent()` encounters a `ToolCallContentPart` WITHOUT `anthropic.type == "mcp-tool-use"` in `ProviderOptions`
- **THEN** it emits a regular `BetaToolUseBlockParam` as before (existing behavior unchanged)

#### Scenario: Regular tool result not converted to MCP

- **WHEN** `convertToolContent()` encounters a `ToolResultContentPart` whose `ToolCallID` is NOT in the `mcpToolUseIDs` set
- **THEN** it emits a regular `BetaToolResultBlockParam` as before (existing behavior unchanged)

### Requirement: Anthropic MCP option presence distinctions

Absent authorization token SHALL differ from explicit empty string. Unless a widened tool choice overrides `enabled`, absent enabled SHALL differ from explicit false. Non-nil empty AllowedTools SHALL remain an explicitly empty array.

#### Scenario: Anthropic MCP option presence distinctions

- **WHEN** MCP configuration supplies token pointer to "", enabled pointer to false and non-nil empty AllowedTools
- **THEN** native configuration SHALL emit the empty token, false enabled and [] allowed tools, unlike absent members
