## MODIFIED Requirements

### Requirement: Request conversion to Converse format

The provider SHALL translate `provider.CallOptions` into the AWS Bedrock Converse request shape (`system`, `messages`, `inferenceConfig`, `toolConfig`, `additionalModelRequestFields`, `additionalModelResponseFieldPaths`) before each call. When a user text or inline image part opts into selective guard content, its guarded form SHALL replace only that part's ordinary Converse content block.

#### Scenario: System messages

- **WHEN** the call's prompt begins with one or more `SystemMessage` parts
- **THEN** they are emitted under the `system` array as `{text: <content>}` blocks in order, before any user/assistant messages

#### Scenario: User text message

- **WHEN** the prompt contains a `UserMessage` with a text part without an enabled per-part `guardContent` option
- **THEN** the request includes `{role: "user", content: [{text: "<content>"}]}`

#### Scenario: Supported user document media type

- **WHEN** a user file part uses one of the supported document media types
- **THEN** the request emits a Converse document block using the mapping `application/pdf` to `pdf`, `text/csv` to `csv`, `application/msword` to `doc`, `application/vnd.openxmlformats-officedocument.wordprocessingml.document` to `docx`, `application/vnd.ms-excel` to `xls`, `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet` to `xlsx`, `text/html` to `html`, `text/plain` to `txt`, or `text/markdown` to `md`
- **AND** the document bytes are preserved and the filename-derived name is sanitized to the Bedrock-compatible form

#### Scenario: Top-level inline media type resolution

- **WHEN** an inline user file part supplies raw bytes or base64 with an incomplete media type
- **THEN** request conversion checks the existing Converse inference signatures for the declared top-level type at byte offset zero
- **AND** base64 detection decodes only the first 24 encoded characters, while emitted request blocks retain the original attachment bytes
- **AND** recognized PNG, PDF, and WebM signatures under their corresponding top-level types produce image, document, and video blocks, respectively
- **AND** recognizing a signature does not add a Converse format; an inferred BMP produces an unsupported-image error

#### Scenario: General-purpose detection does not expand Bedrock inference

- **WHEN** raw or successfully prefix-decoded base64 data with an incomplete media type supplies an audio file declared as audio, an AVI declared as video, or a signature that appears only after an ID3 tag
- **THEN** request conversion returns the missing-subtype error before issuing an HTTP request

#### Scenario: Inline text document data

- **WHEN** a user file part carries inline text data and its media type is not a full type/subtype value
- **THEN** request conversion treats the media type as `text/plain`, UTF-8 encodes the text as base64 document bytes, and sanitizes the filename-derived name
- **AND** a full unsupported media type still returns an error

#### Scenario: Document name sanitation and stable fallback

- **WHEN** a user or tool-result document has a filename such as `John's  report.txt`, a name over 200 characters, or `.txt`
- **THEN** Converse uses `Johns report`, the first 200 characters of the sanitized base name, or a generated `document-N` name respectively
- **AND** sanitation strips the extension, collapses whitespace, removes characters outside ASCII letters, digits, spaces, `()[]-`, trims and caps at 200 characters before the final trim; identical names remain stable for prompt caching

#### Scenario: Unsupported user document media type

- **WHEN** a user file part contains base64 data with an unsupported non-image media type such as `application/octet-stream`
- **THEN** request conversion returns an error identifying the unsupported media type before issuing an HTTP request
- **AND** the provider MUST NOT coerce the file to a `txt` document

#### Scenario: Unsupported user file data source

- **WHEN** a user file part carries unsupported URL data (for example, a non-S3 URL) or a provider reference
- **THEN** request conversion returns an unsupported-functionality error before issuing an HTTP request
- **AND** the provider MUST NOT silently drop the file or degrade the error to a warning

#### Scenario: Supported image media types

- **WHEN** a user file part carries inline image data
- **THEN** only `image/jpeg`, `image/png`, `image/gif`, and `image/webp` are accepted as Bedrock image formats
- **AND** non-upstream aliases such as `image/jpg` and unsupported formats such as `image/avif` return an error

#### Scenario: Final assistant prefill whitespace

- **WHEN** the final prompt block is an assistant block and its final source message ends with text containing surrounding whitespace after foreign empty text is filtered
- **THEN** that final text is trimmed before it is emitted to Converse, while every other retained text part and signed reasoning text are emitted byte-for-byte unchanged
- **AND** both prefill trimming and the whitespace-only text check use ECMAScript `String.prototype.trim()` semantics, which remove U+FEFF, U+2028, U+2029, and ordinary spaces at the edges but keep U+0085 and interior whitespace

#### Scenario: Foreign empty assistant text is not replayed

- **WHEN** an assistant text part is exactly empty and has non-nil provider options with no non-null `amazonBedrock` or `bedrock` entry
- **THEN** the part SHALL be removed before determining the source's last part for prefill trimming and message cache placement, even alongside signed reasoning
- **AND** the handling of empty text with native Bedrock options or with no provider options SHALL remain unchanged

Current wire limitation: Go retains the native empty text slot next to signed reasoning but encodes it as `{}` rather than the pinned upstream converter's `{"text":""}`. This filtering does not change that representation. Synthetic request tests verify signed bytes and slot placement; they do not establish service acceptance of the empty slot.

#### Scenario: Assistant tool call

- **WHEN** the prompt contains an `AssistantMessage` with a `ToolCallPart` of name `lookup` and input `{"q": "x"}`
- **THEN** the assistant message content includes `{toolUse: {toolUseId, name: "lookup", input: {"q": "x"}}}`

#### Scenario: Assistant tool call with serialized object input

- **WHEN** a tool call in assistant history has string-valued input that parses once to a JSON object accepted by the registered upstream parser
- **THEN** the request SHALL use that object as `toolUse.input`

#### Scenario: Structured replay uses Go JSON value handling

- **WHEN** accepted input text decodes to an object
- **THEN** Converse conversion SHALL serialize it without rounding JSON numbers through a floating-point type, keep the last value for duplicate members, and use ordinary Go JSON decoding for Unicode (unpaired surrogate escapes become U+FFFD)

#### Scenario: Assistant tool call with malformed or non-object input text

- **WHEN** the call has input text that is malformed, rejected by the parser, or parses to an array, scalar, or null
- **THEN** the request SHALL set `toolUse.input` to an object with `rawInvalidInput` set to the original string

#### Scenario: Tool result message

- **WHEN** the prompt contains a `ToolMessage` with a tool result for tool call id `abc`
- **THEN** the request emits a user-role message with `{toolResult: {toolUseId: "abc", content: [...]}}` content (Converse collapses tool results into the user role)

#### Scenario: Assistant-role tool results

- **WHEN** an assistant message contains tool-result parts, such as provider-executed results replayed after their tool calls
- **THEN** each run of tool results is emitted as user-role `toolResult` content between the assistant content before and after it, preserving part order
- **AND** the results use the same output conversion, tool call ID normalization, document naming and rejection rules as tool-role results
- **AND** user content that follows a user message carrying tool results is appended to that message, while a leading tool result after plain user content still starts a separate user message, matching upstream
- **AND** after filtering foreign empty text, an assistant message cache point follows the tool results when the source message ends with one, and otherwise follows that source message's trailing assistant content when it emits any

#### Scenario: Inference config mapping

- **WHEN** the consumer sets `MaxOutputTokens=512`, `Temperature=0.5`, `TopP=0.9`, `TopK=20`, `StopSequences=["END"]`
- **THEN** the request body's `inferenceConfig` is `{maxTokens: 512, temperature: 0.5, topP: 0.9, topK: 20, stopSequences: ["END"]}`

#### Scenario: Tools and tool choice

- **WHEN** the consumer supplies function tools and `ToolChoice = required`
- **THEN** the request body includes `toolConfig.tools` with each tool's name, description, and JSON schema, and `toolConfig.toolChoice = {any: {}}`

#### Scenario: Specific tool choice on a non-Anthropic model

- **WHEN** the consumer supplies function tools to a non-Anthropic model and the effective tool choice after response-format routing is the tool named `weather`
- **THEN** `toolConfig.tools` SHALL contain only `weather` and `toolConfig.toolChoice` SHALL be `{tool: {name: "weather"}}`

#### Scenario: Auto tool choice

- **WHEN** the consumer sets `ToolChoice = auto`
- **THEN** the request body includes `toolConfig.toolChoice = {auto: {}}`

#### Scenario: Unsupported parameters produce warnings

- **WHEN** the consumer sets `FrequencyPenalty`, `PresencePenalty`, or `Seed`
- **THEN** the call returns a `Warning{Type: "unsupported", Feature: "<param>"}` for each unset Converse field and omits it from the request

#### Scenario: Temperature clamping

- **WHEN** the consumer sets `Temperature` outside `[0, 1]` for a model that accepts it and requires Bedrock temperature normalization
- **THEN** the request body clamps the value to the nearest bound and emits a `Warning{Type: "unsupported", Feature: "temperature", Details: "...clamped..."}`

#### Scenario: Newer Claude models reject sampling parameters

- **WHEN** a supported Claude model that rejects sampling parameters is called with temperature, topK, and topP, even with thinking disabled
- **THEN** the request omits all three and emits a model-specific unsupported warning for each; older models retain supported sampling settings

#### Scenario: OpenAI Converse models reject unsupported inference settings

- **WHEN** an OpenAI model is called with stop sequences, temperature, and topP
- **THEN** the request omits stop sequences for all OpenAI models and omits temperature and topP for non-GPT-OSS OpenAI models, with an unsupported warning per omitted field
