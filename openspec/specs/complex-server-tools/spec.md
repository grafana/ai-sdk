## Purpose

Support Anthropic complex server-executed tools (code execution, computer use, text editor, bash) in both streaming and non-streaming paths, including tool definition conversion, input rewriting for code execution sub-tools, result block handling, and dynamic tool flagging.

## Requirements

### Requirement: Code execution tool definitions

convertProviderTool SHALL support anthropic.code_execution_20250522, anthropic.code_execution_20250825 and anthropic.code_execution_20260120, producing corresponding Anthropic SDK types with name code_execution. The first two SHALL return code-execution-2025-05-22 and code-execution-2025-08-25 betas for the request; 20260120 SHALL return none.

#### Scenario: code_execution_20250522 tool definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.code_execution_20250522"`
- **THEN** it produces a tool with `type: "code_execution_20250522"` and `name: "code_execution"`
- **AND** returns beta `"code-execution-2025-05-22"`

#### Scenario: code_execution_20250825 tool definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.code_execution_20250825"`
- **THEN** it produces a tool with `type: "code_execution_20250825"` and `name: "code_execution"`
- **AND** returns beta `"code-execution-2025-08-25"`

#### Scenario: code_execution_20260120 tool definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.code_execution_20260120"`
- **THEN** it produces a tool with `type: "code_execution_20260120"` and `name: "code_execution"`
- **AND** returns no beta header

### Requirement: Computer use tool definitions

convertProviderTool SHALL support `anthropic.computer_20241022`, `anthropic.computer_20250124` and `anthropic.computer_20251124`, with matching dated API types and name computer. Their betas SHALL be computer-use-2024-10-22, computer-use-2025-01-24 and computer-use-2025-11-24 respectively. Numeric displayWidthPx/displayHeightPx and present numeric displayNumber SHALL be extracted from Args; only 20251124 SHALL map boolean enableZoom to enable_zoom.

#### Scenario: computer_20241022 with display dimensions

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.computer_20241022"` and `Args: {"displayWidthPx": 1920, "displayHeightPx": 1080}`
- **THEN** it produces a tool with `type: "computer_20241022"`, `name: "computer"`, `display_width_px: 1920`, `display_height_px: 1080`
- **AND** returns beta `"computer-use-2024-10-22"`

#### Scenario: computer_20250124 with display number

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.computer_20250124"` and `Args: {"displayWidthPx": 1920, "displayHeightPx": 1080, "displayNumber": 1}`
- **THEN** it produces a tool with `type: "computer_20250124"`, `name: "computer"`, `display_width_px: 1920`, `display_height_px: 1080`, `display_number: 1`
- **AND** returns beta `"computer-use-2025-01-24"`

#### Scenario: computer_20251124 with enable zoom

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.computer_20251124"` and `Args: {"displayWidthPx": 1920, "displayHeightPx": 1080, "enableZoom": true}`
- **THEN** it produces a tool with `type: "computer_20251124"`, `name: "computer"`, `display_width_px: 1920`, `display_height_px: 1080`, `enable_zoom: true`
- **AND** returns beta `"computer-use-2025-11-24"`

### Requirement: Text editor tool definitions

convertProviderTool SHALL support `anthropic.text_editor_20241022`, `anthropic.text_editor_20250124`, `anthropic.text_editor_20250429` and `anthropic.text_editor_20250728` with matching dated API types. The first two SHALL use str_replace_editor, later versions str_replace_based_edit_tool. Betas SHALL be computer-use-2024-10-22 for 20241022, computer-use-2025-01-24 for 20250124/20250429, none for 20250728. Earlier versions SHALL have no args.

#### Scenario: text_editor_20241022 definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.text_editor_20241022"`
- **THEN** it produces a tool with `type: "text_editor_20241022"` and `name: "str_replace_editor"`
- **AND** returns beta `"computer-use-2024-10-22"`

#### Scenario: text_editor_20250429 definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.text_editor_20250429"`
- **THEN** it produces a tool with `type: "text_editor_20250429"` and `name: "str_replace_based_edit_tool"`
- **AND** returns beta `"computer-use-2025-01-24"`

#### Scenario: text_editor_20250728 with maxCharacters

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.text_editor_20250728"` and `Args: {"maxCharacters": 50000}`
- **THEN** it produces a tool with `type: "text_editor_20250728"`, `name: "str_replace_based_edit_tool"`, `max_characters: 50000`
- **AND** returns no beta header

#### Scenario: text_editor_20250124 definition

- **WHEN** convertProviderTool receives ID anthropic.text_editor_20250124
- **THEN** it SHALL emit type text_editor_20250124, name str_replace_editor and beta computer-use-2025-01-24 without args

### Requirement: Bash tool definitions

The Anthropic provider SHALL support the following bash provider-defined tool IDs in `convertProviderTool`:

| Tool ID | API type | API name | Beta header |
|---|---|---|---|
| `anthropic.bash_20241022` | `bash_20241022` | `bash` | `computer-use-2024-10-22` |
| `anthropic.bash_20250124` | `bash_20250124` | `bash` | `computer-use-2025-01-24` |

#### Scenario: bash_20241022 definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.bash_20241022"`
- **THEN** it produces a tool with `type: "bash_20241022"` and `name: "bash"`
- **AND** returns beta `"computer-use-2024-10-22"`

#### Scenario: bash_20250124 definition

- **WHEN** `convertProviderTool` receives a provider tool with `ID: "anthropic.bash_20250124"`
- **THEN** it produces a tool with `type: "bash_20250124"` and `name: "bash"`
- **AND** returns beta `"computer-use-2025-01-24"`

### Requirement: Chunk-independent code execution input

For Anthropic server-executed code calls, concatenated input deltas SHALL yield
the same arguments as the final tool call, regardless of provider chunk splits.
Bash and text editor wire names SHALL map through `code_execution`; their wire
names supply the default input discriminator. For generic `code_execution`, a
top-level `code` member supplies the default `programmatic-tool-call` discriminator.
An explicit input `type`, including null, SHALL take precedence.

#### Scenario: Early discriminator for known code tool shapes

- **WHEN** a bash or text editor block streams an object, or a generic code execution block starts with an ordinary `"code":` member
- **THEN** the discriminator is emitted with the first usable input prefix, even when whitespace, the opening brace, or that member is split across deltas
- **AND** later input continues streaming progressively
- **AND** if the provider supplies its own `type` after an early default, the original member is preserved and takes precedence under ordinary last-key-wins decoding

#### Scenario: Generic code member appears later

- **WHEN** a generic `code_execution` block starts with a different member
- **THEN** the input streams incrementally, with at most a possible closing brace and trailing whitespace retained after the first member is recognized
- **AND** a discriminator is added at completion only for a complete JSON object with top-level `code` and without `type`, without reserializing its other members

#### Scenario: Malformed streamed input

- **WHEN** the accumulated code execution input is malformed
- **THEN** the adapter does not repair it or choose a late discriminator from it
- **AND** the final call retains the streamed input, including any default already emitted

### Requirement: Non-streaming programmatic tool call type injection

For unary server_tool_use with wire name `code_execution`, the provider SHALL
inject `"type":"programmatic-tool-call"` if the input object contains `code`
but not `type`.

#### Scenario: Unary input has code but no type

- **WHEN** a unary `code_execution` tool has a `code` member but no `type`
- **THEN** the call contains the original input with `"type":"programmatic-tool-call"` added

### Requirement: Non-streaming input wrapping for code execution sub-tools

When `convertResponse` encounters a `server_tool_use` block with wire name `bash_code_execution` or `text_editor_code_execution`, the full input SHALL be wrapped with a `type` field: `{"type": "<wireName>", ...input}`. The tool name SHALL map through `code_execution`.

#### Scenario: Non-streaming bash_code_execution input wrapping

- **WHEN** `convertResponse` encounters a `server_tool_use` block with name `bash_code_execution` and input `{"code": "ls -la"}`
- **THEN** the serialized input is `{"type":"bash_code_execution","code":"ls -la"}`
- **AND** the tool name is `mapping.toCustomToolName("code_execution")`

#### Scenario: Non-streaming text_editor_code_execution input wrapping

- **WHEN** `convertResponse` encounters a `server_tool_use` block with name `text_editor_code_execution` and input `{"command": "view", "path": "/tmp"}`
- **THEN** the serialized input is `{"type":"text_editor_code_execution","command":"view","path":"/tmp"}`
- **AND** the tool name is `mapping.toCustomToolName("code_execution")`

### Requirement: Dynamic flag for implicit code execution

The adapter SHALL derive the dynamic flag from the prepared request tools, regardless of response format. It SHALL be true for any `web_fetch` or `web_search` tool dated `20260209` or `20260318` unless a prepared tool has type `code_execution_20250522`, `code_execution_20250825`, or `code_execution_20260120`.

#### Scenario: Implicit code execution from a dynamic web tool

- **WHEN** an ordinary or JSON-tool fallback request retains a February or March dynamic web tool and no explicit code-execution provider tool
- **THEN** a `server_tool_use` block for `code_execution` SHALL emit `Dynamic: true` in streaming tool-input-start and tool-call parts and in the unary tool-call part

#### Scenario: Dynamic flag not set when explicit code execution is retained

- **WHEN** the prepared tools contain a dynamic web tool and an explicit code-execution provider tool
- **THEN** code-execution call parts SHALL NOT be marked dynamic by the web-tool rule

#### Scenario: Older web tool alone does not set the flag

- **WHEN** the prepared tools contain only `web_search_20250305`
- **THEN** code-execution call parts SHALL NOT be marked dynamic by the web-tool rule

### Requirement: Code execution result block handling

The provider SHALL handle code_execution_tool_result in stream/unary calls, emitting PartToolResult or GenerateContentPart Type tool-result. ToolName SHALL be mapping.toCustomToolName("code_execution"); ToolCallID SHALL resolve from serverToolCalls using tool_use_id. Subtypes SHALL preserve stdout/stderr/return_code/content for code_execution_result, encrypted_stdout/encrypted_stderr/return_code/content for encrypted_code_execution_result, and error_code for code_execution_tool_result_error.

#### Scenario: Streaming code_execution_result with stdout

- **WHEN** a `code_execution_tool_result` content block arrives with inner type `code_execution_result` containing `stdout: "hello\n"`, `return_code: 0`
- **THEN** the adapter emits a `PartToolResult` with the result data serialized as JSON, `ToolName` set to `mapping.toCustomToolName("code_execution")`, and `ToolCallID` from the `serverToolCalls` map

#### Scenario: Non-streaming encrypted code execution result

- **WHEN** `convertResponse` encounters a `code_execution_tool_result` block with inner type `encrypted_code_execution_result`
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-result"` and the encrypted data serialized in `Output`

#### Scenario: Code execution error result

- **WHEN** a `code_execution_tool_result` content block arrives with inner type `code_execution_tool_result_error` and `error_code: "timeout"`
- **THEN** the emitted tool result contains the error code in its output

### Requirement: Bash code execution result block handling

The Anthropic provider SHALL handle `bash_code_execution_tool_result` content blocks in both streaming and non-streaming paths. The content SHALL be passed through as-is. The tool name SHALL be `mapping.toCustomToolName("code_execution")`.

#### Scenario: Streaming bash code execution result

- **WHEN** a `bash_code_execution_tool_result` content block arrives
- **THEN** the adapter emits a `PartToolResult` with the block's content serialized as JSON, `ToolName` set to `mapping.toCustomToolName("code_execution")`

#### Scenario: Non-streaming bash code execution result

- **WHEN** `convertResponse` encounters a `bash_code_execution_tool_result` block
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-result"` and the content serialized in `Output`, `ToolName` set to `mapping.toCustomToolName("code_execution")`

### Requirement: Text editor code execution result block handling

The Anthropic provider SHALL handle `text_editor_code_execution_tool_result` content blocks in both streaming and non-streaming paths. The content SHALL be passed through as-is. The tool name SHALL be `mapping.toCustomToolName("code_execution")`.

#### Scenario: Streaming text editor code execution result

- **WHEN** a `text_editor_code_execution_tool_result` content block arrives
- **THEN** the adapter emits a `PartToolResult` with the block's content serialized as JSON, `ToolName` set to `mapping.toCustomToolName("code_execution")`

#### Scenario: Non-streaming text editor code execution result

- **WHEN** `convertResponse` encounters a `text_editor_code_execution_tool_result` block
- **THEN** it produces a `GenerateContentPart` with `Type: "tool-result"` and the content serialized in `Output`, `ToolName` set to `mapping.toCustomToolName("code_execution")`

### Requirement: Pre-populated input on content_block_start

When a `content_block_start` event for `tool_use` or `server_tool_use` includes a non-empty `input` object, the stream adapter SHALL pre-serialize the input into `blockState.accumulatedInput` immediately. The `firstDelta` flag SHALL be set to `true` only when the initial input is empty (indicating deltas will follow). When input is pre-populated, no `PartToolInputDelta` events are expected from streaming deltas.

#### Scenario: tool_use with pre-populated input

- **WHEN** a `content_block_start` event arrives with type `tool_use`, `id: "toolu_123"`, `name: "my_tool"`, and `input: {"key": "value"}`
- **THEN** the adapter stores `accumulatedInput: '{"key":"value"}'` in blockState
- **AND** emits `PartToolInputStart` with the tool name and ID
- **AND** when `content_block_stop` arrives, emits `PartToolCall` with the pre-serialized input

#### Scenario: server_tool_use with pre-populated input

- **WHEN** a `content_block_start` event arrives with type `server_tool_use`, `id: "stu_123"`, `name: "code_execution"`, and `input: {"code": "print('hi')"}`
- **THEN** the adapter stores the pre-serialized input in blockState
- **AND** the `firstDelta` flag is `false` (input already present)

### Requirement: Pre-populated content on message_start

When a `message_start` event includes a non-empty `content` array containing `tool_use` blocks, the stream adapter SHALL emit the full tool-input lifecycle for each block: `PartToolInputStart` -> `PartToolInputDelta` (with the serialized input) -> `PartToolInputEnd` -> `PartToolCall`. Caller metadata SHALL be extracted and attached if present.

#### Scenario: message_start with tool_use content

- **WHEN** a `message_start` event arrives with `content: [{type: "tool_use", id: "toolu_123", name: "my_tool", input: {"key": "value"}}]`
- **THEN** the adapter emits `PartToolInputStart` with `ToolName: "my_tool"`, `ToolCallID: "toolu_123"`
- **AND** emits `PartToolInputDelta` with `'{"key":"value"}'`
- **AND** emits `PartToolInputEnd`
- **AND** emits `PartToolCall` with the serialized input and caller metadata if present

#### Scenario: message_start with no content

- **WHEN** a `message_start` event arrives with `content: null` or `content: []`
- **THEN** no additional events are emitted

#### Scenario: message_start with tool_use with caller

- **WHEN** a `message_start` event arrives with a `tool_use` block that has `caller: {type: "code_execution_20250825", tool_id: "toolu_456"}`
- **THEN** the `PartToolCall` includes `ProviderMetadata` with `{"anthropic": {"caller": {"type": "code_execution_20250825", "toolId": "toolu_456"}}}`

### Requirement: Anthropic text-editor 20250728 character limit

Only text_editor_20250728 SHALL extract `maxCharacters` from Args as a numeric value and map it to `max_characters`.

#### Scenario: Anthropic text-editor 20250728 character limit

- **WHEN** anthropic.text_editor_20250728 has maxCharacters:50000
- **THEN** the native tool SHALL contain max_characters:50000, without a beta

### Requirement: Anthropic container skills request mapping
When `AnthropicOptions.Container.Skills` is non-empty, the request SHALL send `container` with `id` (when set) and each skill's `type`, `skill_id` and `version` (when non-empty). Skill `type` SHALL be `anthropic` or `custom`; any other type SHALL fail request building. An `anthropic` skill SHALL use `skillId`.

#### Scenario: Unknown skill type
- **WHEN** a skill has a type other than `anthropic` or `custom`
- **THEN** request building SHALL return an error and SHALL send no request

### Requirement: Anthropic custom skill reference resolution
A `custom` skill SHALL take its `skill_id` only from `providerReference["anthropic"]`. A custom skill without `providerReference`, or whose reference has no `anthropic` entry, SHALL fail request building and list the available providers. A custom skill whose `anthropic` entry is empty or `null` SHALL fail request building with an empty-reference error instead of sending an empty `skill_id`.

#### Scenario: Custom skill provider reference
- **WHEN** a request sends `{type: custom, providerReference: {anthropic: "skill_01X"}}` beside `{type: anthropic, skillId: pptx}`
- **THEN** the body SHALL contain `skills: [{type: anthropic, skill_id: pptx}, {type: custom, skill_id: skill_01X}]`

#### Scenario: Reference without anthropic entry
- **WHEN** a custom skill's `providerReference` has only an `openai` entry
- **THEN** request building SHALL return an error naming provider `anthropic` and the available providers, and SHALL send no request

#### Scenario: Custom skill without providerReference
- **WHEN** a custom skill sets `skillId` and no `providerReference`
- **THEN** request building SHALL return the same error as a reference without an `anthropic` entry, and SHALL send no request

#### Scenario: Empty anthropic reference
- **WHEN** a custom skill sends `providerReference: {anthropic: ""}` or `providerReference: {anthropic: null}`
- **THEN** request building SHALL return an empty-reference error for provider `anthropic`, and SHALL send no request

### Requirement: Anthropic container skills betas and warning
A non-empty skills list SHALL add the `code-execution-2025-08-25`, `skills-2025-10-02` and `files-api-2025-04-14` betas, deduplicated with tool and explicit betas. When no `anthropic.code_execution_20250825` or `anthropic.code_execution_20260120` tool is declared, the call SHALL return an `other` warning with message `code execution tool is required when using skills` and SHALL still send the request.

#### Scenario: Skills without a code-execution tool
- **WHEN** a request has skills and no code-execution provider tool
- **THEN** the `anthropic-beta` header SHALL contain all three betas once and the warnings SHALL contain the code-execution message

#### Scenario: Skills with code execution 20250825
- **WHEN** a request has skills and the `anthropic.code_execution_20250825` tool
- **THEN** the header SHALL contain `code-execution-2025-08-25` once and no code-execution warning SHALL be returned

#### Scenario: Skills with code execution 20260120
- **WHEN** a request has skills and the `anthropic.code_execution_20260120` tool
- **THEN** the header SHALL contain `code-execution-2025-08-25` once and no code-execution warning SHALL be returned
