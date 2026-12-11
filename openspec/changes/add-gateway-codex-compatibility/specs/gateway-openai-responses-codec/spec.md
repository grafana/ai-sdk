## MODIFIED Requirements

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

## ADDED Requirements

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
The codec SHALL return the reasoning of a provider response in `encrypted_content` of the `reasoning` output item as an opaque, versioned envelope holding the provider reasoning content and metadata needed to send it back, the provider type and the served model. A replayed `reasoning` item SHALL be restored to the provider prompt only when its envelope is well formed, within the size limit, and names the same provider type and model as the selected target. Otherwise the codec SHALL drop the item, SHALL NOT refuse the request, and SHALL count the drop. A `reasoning` item without `encrypted_content` or with a value that is not an envelope SHALL be dropped. The envelope SHALL carry no gateway secret and SHALL NOT widen what a caller can already put in an assistant message.

#### Scenario: Same provider and model
- **WHEN** a reasoning item emitted for an Anthropic model is replayed to the same model
- **THEN** the provider prompt SHALL hold the provider reasoning content with its signature before the tool call that followed it

#### Scenario: Fallback or model change
- **WHEN** a replayed reasoning item names a different provider type or model than the selected target, for example after a fallback
- **THEN** the codec SHALL drop the item and serve the request

#### Scenario: Forged or oversized envelope
- **WHEN** `encrypted_content` is not a valid envelope or exceeds the size limit
- **THEN** the codec SHALL drop the item and SHALL NOT pass its content to the provider

### Requirement: Unsupported client mode refusal
The codec SHALL answer a request that carries an `additional_tools` input item, which the Responses Lite request shape uses, with `400` and a distinct fixed error document whose `code` is `unsupported_client_mode`. The document SHALL be fixed text that does not echo request content, and `param` SHALL be null.

#### Scenario: Responses Lite request
- **WHEN** a request holds an `additional_tools` input item
- **THEN** the codec SHALL respond `400` with `code` `unsupported_client_mode` and SHALL NOT call a provider
