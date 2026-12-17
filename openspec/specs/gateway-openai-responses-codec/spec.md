# gateway-openai-responses-codec Specification

## Purpose
Define the OpenAI Responses API subset the Gateway codec accepts, how it encodes provider output as Responses JSON and SSE, and how it reports failures, so Codex and other Responses clients can use Gateway models.

## Requirements

### Requirement: Responses request subset
The codec SHALL accept a `POST /v1/responses` JSON body with only these fields: `model`, `input`, `stream`, `tools`, `tool_choice`, `parallel_tool_calls`, `reasoning`, `text`, `max_output_tokens`, `temperature` (0 to 2), `top_p` (0 to 1), `store` (required, `false`, because OpenAI clients treat an absent `store` as `true` and replay items by reference, which the codec refuses), `include` (only `reasoning.encrypted_content`), `prompt_cache_key` and `client_metadata`. It SHALL refuse any other field with a fixed `400` error document and SHALL NOT drop a field silently. A refusal because `store` is absent or `true` SHALL set `param` to `store`; every other refusal SHALL leave `param` null. The package SHALL export `WriteError` so a host can write the same envelope for `401` and `413`.

#### Scenario: Codex request fields
- **WHEN** a request carries `store: false`, `include: ["reasoning.encrypted_content"]`, `prompt_cache_key` and `client_metadata`
- **THEN** the codec SHALL accept it
- **AND** `prompt_cache_key` and `client_metadata` SHALL NOT change the provider call

#### Scenario: Refused fields
- **WHEN** a request carries `previous_response_id`, `store: true`, `instructions` or any other unlisted field
- **THEN** the codec SHALL respond `400` with the fixed `invalid_request` document and SHALL NOT call a provider

#### Scenario: Output token limit
- **WHEN** a request supplies `max_output_tokens` as an integer between 1 and 2147483647 inclusive
- **THEN** the codec SHALL pass the same limit in the provider call options
- **AND** the codec SHALL leave the override unset when the field is omitted or `null`
- **AND** an out-of-range integer or a non-integer value other than `null` SHALL receive the fixed `400` error document with a null `param`, without a provider call

### Requirement: Responses input items
The codec SHALL accept `input` as a string or as a list of `message`, `function_call`, `function_call_output`, `reasoning` and `web_search_call` items. Message content SHALL be `input_text`, `output_text` or `input_image` parts; an `input_image` `detail` of `auto`, `low`, `high` or `original` SHALL be accepted and not applied, a message `phase` SHALL be accepted and ignored, and reasoning `content` SHALL be accepted and dropped. A `function_call` `namespace` SHALL select the tool declared under that namespace with that `name`, and an absent or empty `namespace` SHALL select the top-level function. A `web_search_call` item SHALL be accepted and dropped. A `function_call_output` `output` SHALL be a string or a list of `input_text` parts, which the codec joins. `system` and `developer` messages SHALL become provider system messages in their input position. Every `function_call_output` SHALL answer an earlier `function_call` of the same `call_id`. Other items and parts SHALL be refused.

#### Scenario: Developer message is the system prompt
- **WHEN** the first input item is a `developer` message followed by a `user` message
- **THEN** the provider prompt SHALL start with a system message holding the developer text

#### Scenario: Function call continuation
- **WHEN** input holds a `function_call` and a `function_call_output` with the same `call_id`
- **THEN** the provider prompt SHALL hold an assistant tool call and a tool result for that call

#### Scenario: Namespaced function call continuation
- **WHEN** input holds a `function_call` with `namespace` `multi_agent_v1` and `name` `spawn_agent`, declared in a `namespace` tool, and a `function_call_output` with the same `call_id`
- **THEN** the provider prompt SHALL hold an assistant tool call under the flat name the codec assigned to that pair, and a tool result for it

#### Scenario: Unknown namespace pair
- **WHEN** input holds a `function_call` whose `namespace` and `name` match no declared tool
- **THEN** the codec SHALL respond `400` with the fixed `invalid_request` document

#### Scenario: Image parts
- **WHEN** a user message holds an `input_image` part
- **THEN** the codec SHALL accept an `https`, `http` or base64 image data URL with `detail` absent or one of `auto`, `low`, `high` and `original`, and refuse any other URL or detail

#### Scenario: Web search history
- **WHEN** input holds a `web_search_call` item
- **THEN** the codec SHALL accept it and SHALL NOT pass it to the provider

#### Scenario: Refused input items
- **WHEN** input holds a `custom_tool_call`, a `custom_tool_call_output`, an `input_file` part or a `function_call_output` with no matching call
- **THEN** the codec SHALL respond `400` with the fixed `invalid_request` document

#### Scenario: Reasoning replay
- **WHEN** input holds a `reasoning` item with summaries and `encrypted_content`
- **THEN** the codec SHALL validate the item and restore it to the provider prompt only as the Reasoning envelope requirement allows, and otherwise drop it without refusing the request

### Requirement: Responses tools and settings
The codec SHALL accept `function` tools with a valid unique name, `namespace` tools whose nested tools are all `function` tools, the hosted `web_search` tool, `tool_choice` of `auto`, `none`, `required` or a named declared top-level function, `reasoning.effort` and `reasoning.summary`, and `text.format` of `text`, `json_object` or `json_schema` with `text.verbosity`. A tool without `strict` SHALL reach the provider with `strict` unset. It SHALL refuse `custom` tools, a `namespace` tool that nests any other type, and every other tool type.

#### Scenario: Hosted and custom tools
- **WHEN** a request declares a `web_search` tool with `external_web_access` and `search_content_types`
- **THEN** the codec SHALL accept the request and the provider call SHALL hold no web search tool
- **AND** a request that declares a `custom` tool such as `apply_patch`, or a `namespace` tool that nests one, SHALL get `400` with the fixed `invalid_request` document

#### Scenario: Backend-specific settings
- **WHEN** a request with `parallel_tool_calls: false` and `reasoning.summary: "auto"` reaches an OpenAI target
- **THEN** the OpenAI provider options SHALL set `store: false`, `parallelToolCalls: false` and `reasoningSummary: "auto"`
- **AND** an Anthropic target SHALL instead receive `disableParallelToolUse: true`

### Requirement: Responses stream event order
A streaming response SHALL be SSE whose events follow the OpenAI API order: `response.created`, then `response.in_progress`, then output items, then one terminal event. Each item SHALL start with `response.output_item.added` and end with `response.output_item.done` carrying the complete item, and no delta SHALL precede its item's added event. Events SHALL carry increasing `sequence_number` values.

#### Scenario: Text item
- **WHEN** a provider streams a text block
- **THEN** the codec SHALL emit `response.output_item.added` for a `message` item, `response.content_part.added`, one `response.output_text.delta` per non-empty delta, `response.output_text.done`, `response.content_part.done` and `response.output_item.done`

#### Scenario: Function call item
- **WHEN** a provider streams tool input and a final tool call
- **THEN** the codec SHALL emit `response.output_item.added` for a `function_call` item, `response.function_call_arguments.delta` events, `response.function_call_arguments.done` and `response.output_item.done`

#### Scenario: Reasoning item
- **WHEN** a provider streams consecutive reasoning blocks
- **THEN** the codec SHALL emit one `reasoning` item whose non-empty blocks are summary parts, each wrapped in `response.reasoning_summary_part.added` and `response.reasoning_summary_part.done` and ended by `response.reasoning_summary_text.done`
- **AND** the item SHALL carry no `encrypted_content`

### Requirement: Responses terminal events
A stream SHALL end in `response.completed` for stop or tool-calls, `response.incomplete` with reason `max_output_tokens` for length or `content_filter` for content filter, and `response.failed` for a failure while the request context is live. A provider error part SHALL terminate the response without consuming a later finish. A response finalized from a provider finish SHALL carry complete output and its reported usage.

#### Scenario: Length finish
- **WHEN** the provider finishes with a length reason
- **THEN** the last event SHALL be `response.incomplete` with `incomplete_details.reason: "max_output_tokens"`

#### Scenario: Stream error precedes a length finish
- **WHEN** the provider emits a recognized native error part after output, even when its message is empty, and a later finish reports length and usage
- **THEN** the stream SHALL end with a single `response.failed` using the existing public classification and SHALL NOT emit `response.incomplete`
- **AND** no usage from the later finish SHALL be projected

#### Scenario: Failure after a finish
- **WHEN** the provider finishes and then fails before it closes the stream
- **THEN** the stream SHALL end in `response.failed` alone, with every added item done and no `incomplete_details`

#### Scenario: Request context ends
- **WHEN** the client cancels or the request deadline passes during a stream
- **THEN** the codec SHALL stop writing without a terminal event, as the Chat Completions adapter does

#### Scenario: Usage
- **WHEN** the provider reports input, cached, output and reasoning tokens
- **THEN** `response.completed` SHALL carry `input_tokens`, `input_tokens_details.cached_tokens`, `input_tokens_details.cache_write_tokens` (zero when the provider does not report it), `output_tokens`, `output_tokens_details.reasoning_tokens` and `total_tokens`, equal to input plus output tokens, in `usage`

### Requirement: Responses failure mapping
A tool call whose arguments are not a JSON object SHALL fail the response, including under a length or content-filter finish. Failures SHALL use a fixed mapping from `execution.Category` to an HTTP status and an error code with a fixed message. A failure before the stream starts SHALL be an HTTP error document. A failure after `response.created` SHALL be a `response.failed` event whose `response.error` carries the code. Provider error text SHALL NOT appear in any body or event.

#### Scenario: Category mapping
- **WHEN** the runtime classifies a failure
- **THEN** the status and code SHALL be:
  - invalid request, BYOK credentials, BYOK selector and gateway control: `400` `invalid_request`
  - permission: `403` `permission_denied`
  - model not found: `404` `model_not_found`
  - failed dependency and catalog configuration: `424` `failed_dependency`
  - rate limit: `429` `rate_limit_exceeded`
  - cancellation: `499` `canceled`
  - upstream and provider stream: `502` `upstream_error`
  - overload and unavailable: `503` `unavailable`
  - timeout: `504` `timeout`
  - internal and anything else: `500` `internal_error`

#### Scenario: Provider error text is withheld
- **WHEN** a provider fails with a message that names a secret
- **THEN** no response body or event SHALL contain that message

#### Scenario: Invalid provider output
- **WHEN** a provider calls an undeclared tool, breaks a strict tool schema or ends without a finish
- **THEN** a stream SHALL end in `response.failed` with `upstream_error` and a unary call SHALL respond `502` `upstream_error`

#### Scenario: Runtime lifecycle violation
- **WHEN** the runtime refuses a stream part that breaks an output lifecycle rule, such as a finish while text is open
- **THEN** the stream SHALL end in `response.failed` with the code for the runtime's category, `internal_error`

#### Scenario: Interrupted provider finish
- **WHEN** the provider emits an otherwise valid `interrupted` finish, with or without open content blocks
- **THEN** the codec SHALL retain emitted partial output and end in one `response.failed` with `upstream_error`, not `response.completed` or `response.incomplete`
- **AND** an inspection denial SHALL still produce its permission failure, and a malformed interrupted finish SHALL still produce `internal_error`

### Requirement: Responses unary response
A request without `stream: true` SHALL return one `response` object with `status`, the complete `output` items in provider order, `incomplete_details` for a length or content-filter finish, and `usage` when known, using the same item shapes as the stream's `response.output_item.done` events, so each provider text block is its own `message` item.

#### Scenario: Unary text and function call
- **WHEN** a provider returns text and a declared tool call
- **THEN** the response SHALL hold a `message` item and a `function_call` item with the call's `call_id`, `name` and `arguments`

### Requirement: Responses codec handler
The package SHALL expose a handler for exactly `POST /v1/responses` with a JSON content type, built over the host execution runtime. The Gateway route table SHALL mount it on the namespace and catalog Responses routes, and the package SHALL expose a host error writer for refused callers.

#### Scenario: Handler route boundary
- **WHEN** the handler receives another path, a query string, another method or a non-JSON body
- **THEN** it SHALL respond with the fixed `404`, `405` or `415` document

### Requirement: Official client comparison over recordings

Each in-scope recorded OpenAI input SHALL be replayed to `openai-go` and to the `openai` Node SDK twice, once directly and once through the Go OpenAI provider and the codec. The two results SHALL match on output item types and order, message text, function call names and arguments, reasoning summaries and usage, excluding IDs and timestamps.

#### Scenario: Recorded inputs in scope

- **WHEN** the codec comparison runs
- **THEN** it SHALL cover `simple-text`, `tool-call`, `parallel-tool-calls`, `multi-tool-chain`, `reasoning-text`, `reasoning-tool-use` and the `structured-array-output`, `structured-choice-output`, `structured-json-output`, `structured-json-output-length` and `structured-json-raw-output` recordings
- **AND** it SHALL NOT add or change any recording

#### Scenario: Additional mounted comparison

- **WHEN** the authenticated namespace route is exercised by the recorded successful stream comparison defined by `conformance-testing`
- **THEN** the selection SHALL cover distinct supported stream and format families, including the property-name schema projection
- **AND** a completed recording with the same native schema and no output limit SHALL NOT be required as a separate mounted terminal or format case

### Requirement: Hosted web search
The codec SHALL NOT pass a `web_search` tool to the provider. A request that declares one SHALL be served, SHALL record a warning that the feature is unsupported, and SHALL count it. A named `tool_choice` that selects `web_search` or a namespaced function SHALL be refused with the fixed `invalid_request` document.

#### Scenario: Warning for the dropped tool
- **WHEN** a request declares a `web_search` tool
- **THEN** the codec SHALL record an unsupported feature warning for `web_search`
- **AND** the response SHALL be the same as for the request without the tool

#### Scenario: Named choice of an unsupported tool
- **WHEN** `tool_choice` names `web_search`
- **THEN** the codec SHALL respond `400` with the fixed `invalid_request` document

### Requirement: Namespace tools
The codec SHALL give each function nested in a `namespace` tool a provider tool name that is unique within the request, matches the character set and length every supported provider accepts, and is the same for the same `(namespace, name)` pair across requests, so replayed history still matches. It SHALL NOT change the name of a top-level function tool. When a provider tool call names a flattened tool, the codec SHALL return it as a `function_call` item whose `name` is the original name and whose `namespace` is the original namespace, in `output_item.added`, `output_item.done` and the terminal response. A provider tool call that names no declared tool SHALL fail the stream as an invalid provider output.

#### Scenario: Flat names stay valid and unique
- **WHEN** two namespaces declare a function with the same name, or a namespaced function name would exceed the provider limit
- **THEN** each provider tool name SHALL still be unique and valid
- **AND** each returned `function_call` SHALL carry its own namespace and original name

#### Scenario: Sub-agent call round trip
- **WHEN** the provider calls the flat tool for `multi_agent_v1` `spawn_agent` and the client replays the call with its output
- **THEN** the response SHALL hold a `function_call` with `namespace` `multi_agent_v1` and `name` `spawn_agent`
- **AND** the next request SHALL reach the provider with the same flat name

### Requirement: Reasoning envelope
The codec SHALL return the reasoning of a provider response in `encrypted_content` of the `reasoning` output item as a versioned envelope, holding the provider reasoning content and metadata needed to send it back, the provider type and the served model, encrypted and authenticated with a gateway key so that a caller cannot read, build or change one. A replayed `reasoning` item SHALL be restored to the provider prompt only when its envelope opens under the gateway key, is within the size limit, names the same provider type and model as the selected target, and precedes a tool call. The codec SHALL restore only the target's own provider option namespaces and their reasoning fields (`signature` and `redactedData` for Anthropic and Bedrock, `itemId` and `reasoningEncryptedContent` for OpenAI), so an envelope SHALL NOT widen what a caller can already put in an assistant message. The codec SHALL NOT refuse a request because of an envelope it does not restore, and SHALL count each such drop once per request. That includes a value that does not open, a different provider type or model, reasoning that no tool call follows, and a value too large to issue. A `reasoning` item without `encrypted_content` SHALL be dropped without a count. The envelope SHALL NOT carry the gateway key.

#### Scenario: Same provider and model
- **WHEN** a reasoning item emitted for an Anthropic model is replayed to the same model
- **THEN** the provider prompt SHALL hold the provider reasoning content with its signature at the place it had, before the tool call that followed it
- **AND** two envelopes in one assistant turn SHALL keep their order around assistant text between them

#### Scenario: Fallback or model change
- **WHEN** a replayed reasoning item names a different provider type or model than the selected target, for example after a fallback
- **THEN** the codec SHALL drop the item and serve the request

#### Scenario: Forged, changed or oversized envelope
- **WHEN** `encrypted_content` does not open under the gateway key, for example a value built by a caller, changed, issued under another key, or over the size limit
- **THEN** the codec SHALL drop the item, SHALL count the drop and SHALL NOT pass its content to the provider

#### Scenario: Extra provider options in an envelope
- **WHEN** an envelope that opens holds a provider option namespace or field that is not a reasoning field of the target
- **THEN** the provider call SHALL NOT carry that namespace or field

#### Scenario: Reasoning without a following tool call
- **WHEN** a replayed reasoning item is followed by a user message, or by no tool call at all
- **THEN** the codec SHALL drop the item and count it once for the request

#### Scenario: Value too large to issue
- **WHEN** the reasoning of a response does not fit the envelope size limit
- **THEN** the response SHALL carry no `encrypted_content` for it and the codec SHALL count the drop once

### Requirement: Unsupported client mode refusal
The codec SHALL answer a request that carries an `additional_tools` input item, which the Responses Lite request shape uses, with `400` and a distinct fixed error document whose `code` is `unsupported_client_mode`, before it checks any other part of the body, so the refusal shows even when the body also has an unknown field, a `custom` tool or no `store: false`. The document SHALL be fixed text that does not echo request content, and `param` SHALL be null.

#### Scenario: Responses Lite request
- **WHEN** a request holds an `additional_tools` input item
- **THEN** the codec SHALL respond `400` with `code` `unsupported_client_mode` and SHALL NOT call a provider
