# openai-responses-provider Specification

## Purpose
Define the OpenAI Responses API provider module, including request conversion,
tool preparation, response and stream mapping, provider options, error handling,
and conformance expectations needed to stay aligned with Vercel's upstream AI
SDK behavior.

## Requirements

### Requirement: Provider construction and identity

The `providers/openai` Go module SHALL expose `NewResponses(apiKey, modelID string, opts ...Option) provider.LanguageModel` and `NewResponsesWithClient(client openai.Client, modelID string, opts ...Option) provider.LanguageModel`, backed by Responses via `github.com/openai/openai-go/v4`. Both SHALL implement provider.LanguageModel, report v4 and the supplied modelID, accept functional options, and neither panic nor call the network during construction.

#### Scenario: Construct a Responses model
- **WHEN** `NewResponses("test-key", "gpt-4o")` is called
- **THEN** it returns a non-nil `provider.LanguageModel`
- **AND** `Provider()` is `"openai"`, `ModelID()` is `"gpt-4o"`, and `SpecificationVersion()` is `"v4"`

#### Scenario: Base URL override for testing
- **WHEN** `NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithBaseURL(server.URL)))` is constructed with a trusted TLS test server
- **THEN** subsequent `DoGenerate`/`DoStream` calls target the overridden base URL

#### Scenario: Provider integration supplies a configured client
- **WHEN** a provider integration passes a configured official v4 SDK client to `NewResponsesWithClient`
- **THEN** subsequent model calls retain the client's endpoint, authentication, headers, retries, and transport

#### Scenario: Provider integration overrides identity
- **WHEN** a provider integration constructs a model with `WithProviderName("example.responses")`
- **THEN** `Provider()` returns `"example.responses"`
- **AND** generated provider metadata continues to use the stable `"openai"` namespace
- **AND** OpenAI-specific call options continue to resolve from the `"openai"` namespace

#### Scenario: Default constructor retains Azure-only options
- **WHEN** an existing `NewResponses` model receives only `ProviderOptions["azure"]`
- **THEN** generate and stream requests continue to apply those options

#### Scenario: Empty provider identity override
- **WHEN** a model is constructed with `WithProviderName("")`
- **THEN** `Provider()` remains `"openai"`

#### Scenario: Custom provider identity continues a stored response
- **WHEN** a model with a custom provider identity emits an assistant item ID and that content is included in a later prompt
- **THEN** request conversion emits an `item_reference` for the stored item instead of resending the assistant content

#### Scenario: Azure continuation omits top-level options
- **WHEN** a model configured with an Azure identity emits Azure-namespaced assistant metadata and a later continuation includes that metadata without top-level Azure options
- **THEN** request conversion still reads the Azure item ID and emits an `item_reference`

### Requirement: System message conversion
The provider SHALL convert system messages according to the resolved
`systemMessageMode`: `system` emits a `system` role input item, `developer`
emits a `developer` role input item, and `remove` drops the system message and
emits an `unsupported` warning. The mode SHALL default to `developer` for
reasoning models and `system` otherwise, and SHALL be overridable via the
`systemMessageMode` provider option.

#### Scenario: System mode emits system role
- **WHEN** the model resolves `systemMessageMode == system` and the prompt contains a system message
- **THEN** the request `input` contains an item with role `system` and the system text

#### Scenario: Developer mode for reasoning model
- **WHEN** the model id is a reasoning model and no explicit `systemMessageMode` is set, with a system message present
- **THEN** the request `input` contains an item with role `developer`

#### Scenario: Remove mode drops system message
- **WHEN** `systemMessageMode == remove` and a system message is present
- **THEN** the system message is not sent in `input`
- **AND** an `unsupported` warning for `system messages are removed for this model` is emitted

### Requirement: User and assistant message conversion

User input SHALL use role user and content arrays: text→input_text; image→input_image via image_url/file_id/data URI honoring imageDetail; file→input_file via file_id/file_url or filename+file_data. Unsupported file media SHALL warn/error as upstream. Reconstructed assistant text SHALL use easy-input string content, retain phase, omit stale IDs. Stored assistant text SHALL use item_reference when store=true with an ID.

#### Scenario: User text and image
- **WHEN** a user message contains a text part and an image URL part
- **THEN** the input item content contains an `input_text` part and an `input_image` part with `image_url`

#### Scenario: PDF file part
- **WHEN** a user message contains an `application/pdf` file part with inline data
- **THEN** the input item content contains an `input_file` part carrying the file data and a derived filename

#### Scenario: Provider-reference image uses file ID
- **WHEN** an image file part carries a provider reference containing the active OpenAI or Azure provider key
- **THEN** the input item content SHALL contain an `input_image` part whose `file_id` is the referenced provider-specific identifier

#### Scenario: Provider-reference document uses file ID
- **WHEN** a non-image file part carries a provider reference containing the active OpenAI or Azure provider key
- **THEN** the input item content SHALL contain an `input_file` part whose `file_id` is the referenced provider-specific identifier

#### Scenario: Provider reference lacks the active provider
- **WHEN** a file part carries an empty provider reference or one without the active OpenAI or Azure provider key
- **THEN** request conversion SHALL return an error rather than emitting an empty file input or falling back to another data source

#### Scenario: Stored assistant text becomes an item reference
- **WHEN** store is true and an assistant text part carries an item ID
- **THEN** the request emits an item_reference item for that ID rather than inline text

#### Scenario: Reconstructed assistant text retains phase
- **WHEN** store is false or an assistant text part has no stored item ID
- **THEN** the request emits string content, including an explicitly empty string
- **AND** phase is preserved when present without emitting an incomplete output message

### Requirement: Tool call and tool result conversion

Assistant calls SHALL become function_call or corresponding built-in call items (local_shell_call, shell_call, apply_patch_call, tool_search_call, custom_tool_call when configured); tool-role results SHALL become function_call_output or matching built-in outputs. Undefined tool input SHALL serialize to "{}". Names SHALL resolve through provider-tool mapping before taxonomy dispatch.

#### Scenario: Function call round-trip
- **WHEN** an assistant message contains a tool-call with name `getWeather` and arguments and a following tool result is present
- **THEN** the request contains a `function_call` item and a `function_call_output` item sharing the same `call_id`

#### Scenario: Empty tool input serializes to empty object
- **WHEN** a tool-call part has no input
- **THEN** the serialized `arguments` is `"{}"`, not `"null"`

#### Scenario: Stored provider-executed continuation uses item references
- **WHEN** an assistant provider-executed tool call and result are continued with `store` enabled and OpenAI item ids are available
- **THEN** the request emits the corresponding `item_reference` entries rather than flattening the history into function items
- **AND** distinct call and output item ids, such as hosted tool-search ids, remain distinct

#### Scenario: Stored ordinary function call remains inline
- **WHEN** a stored ordinary client-executed function call has an OpenAI item id and a following function result has its `call_id`
- **THEN** the request emits the inline `function_call` and `function_call_output` with their matching `call_id`, not an `item_reference` for the call item id

#### Scenario: Client provider tool continuation preserves native items
- **WHEN** prior assistant/tool history contains a client-executed local-shell, shell, apply-patch, tool-search, or custom-tool call and result
- **THEN** the request emits the matching native Responses call and output item types
- **AND** the call and output share the original `call_id`

#### Scenario: Non-stored hosted tool history follows tool-specific behavior
- **WHEN** assistant provider-executed tool history is continued with `store` disabled
- **THEN** hosted items are omitted with the upstream warning unless that tool taxonomy supports stateless reconstruction
- **AND** execution-denied synthetic results are omitted

#### Scenario: Approval-correlated denial result is omitted
- **WHEN** a tool-role `execution-denied` result carries `providerOptions.openai.approvalId`, including on an Azure model
- **THEN** the request emits no `function_call_output` for it, because the matching `mcp_approval_response` carries the denial

### Requirement: Function result output conversion

Ordinary results SHALL use function_call_output with original call_id and existing result caller. Scalar error-text and error-JSON SHALL serialize as JSON objects with one error property containing the original text or JSON value, regardless of output schema. Text, JSON and execution-denied SHALL retain their existing string and output-schema encoding rules. Conversion SHALL NOT mutate caller inputs. Scalar output SHALL remain string unless an active-namespace cache breakpoint wraps it.

#### Scenario: Scalar results retain cache precedence and schema encoding
- **WHEN** a function output is text, JSON, error-text, error-JSON, or execution-denied and both its output and tool-result part carry distinct active-namespace cache breakpoints
- **THEN** its `function_call_output.output` is an `input_text` array carrying the output-level breakpoint as `prompt_cache_breakpoint` and the correctly encoded scalar text
- **AND** without an output-level breakpoint the result-part breakpoint applies, and without either breakpoint output remains a string
- **AND** a function tool with an output schema quotes text/denial as JSON string literals, while successful JSON remains JSON-serialized and errors retain their JSON object envelope and denial without a reason uses the default reason

#### Scenario: Generic multipart text and file content
- **WHEN** a generic function result contains mixed text, image data/URL, and non-image file data/URL content elements with per-element cache options
- **THEN** output contains ordered `input_text` text, `input_image` data URI or `image_url` (including optional image detail), and `input_file` `filename` plus base64 `file_data` or `file_url` entries
- **AND** inline non-image data without a filename uses `data`
- **AND** each surviving element carries only its own active-namespace cache breakpoint, even when the result/output also has a scalar breakpoint

#### Scenario: Generic uploaded references resolve by active namespace
- **WHEN** a generic function result contains image and non-image file references with an entry for the active OpenAI or Azure provider namespace
- **THEN** the corresponding typed `input_image` and `input_file` elements carry that entry as `file_id` and preserve image detail and element cache breakpoint
- **AND** a reference missing the active provider entry fails conversion instead of falling back to another namespace or silently dropping the file

#### Scenario: Unsupported generic content is dropped with warning
- **WHEN** a generic multipart function result contains an unsupported content type or file data variant
- **THEN** each unsupported element is omitted with an `other` warning naming `unsupported tool content part type: <type>` or `unsupported tool content part type: file with data type: <type>` respectively
- **AND** supported elements remain in their original order under the same `call_id`

### Requirement: Custom tool result output conversion

Configured custom results SHALL retain custom_tool_call_output and original call_id. Error-text and error-JSON SHALL serialize as JSON objects containing the original value under error, independent of output schemas and without mutating caller inputs. Scalar outputs SHALL stay strings unless an active-namespace breakpoint wraps them in input_text. Multipart text, inline image/file data and image/file URLs SHALL retain typed content, image detail and per-content cache options.

#### Scenario: Custom scalar breakpoint and output identity
- **WHEN** a custom tool result has a scalar output with output-level or result-part active-namespace cache breakpoint
- **THEN** `custom_tool_call_output` retains its `call_id` and wraps the scalar string in one `input_text` with output-level precedence
- **AND** without either breakpoint scalar output remains a string, without function output-schema quoting

#### Scenario: Custom multipart reference warns and drops
- **WHEN** custom multipart output contains a supported text/image/file data or URL element alongside an uploaded reference
- **THEN** supported elements remain typed and ordered with their individual cache breakpoints
- **AND** the uploaded reference is absent and an `other` warning has message `unsupported custom tool content part type: file with data type: reference`
- **AND** no custom reference is represented as `file_id`

### Requirement: Parallel wrapper function result serialization

Grouped parallel function results SHALL retain wrapper call_id, child index order and continuation behavior. Each child SHALL undergo ordinary result conversion, including JSON error envelopes for failed children: scalar strings stay strings, multipart typed arrays become JSON strings; wrapper SHALL join strings with newlines. Unsupported multipart items SHALL warn without reordering. Hosted-tool and invalid/incomplete group dispatch SHALL remain unchanged.

#### Scenario: Ordered multipart and scalar children
- **WHEN** a grouped parallel wrapper receives child results out of index order, including generic multipart output with an uploaded reference and a scalar child
- **THEN** the wrapper emits one `function_call_output` with the wrapper `call_id` and newline-joined child outputs in original child index order
- **AND** the multipart child output is JSON-serialized typed content with its active-namespace `file_id` and per-content cache hints rather than discarded or emitted as separate native blocks

#### Scenario: Scalar child breakpoints preserve their positions
- **WHEN** one or more grouped parallel children have selected scalar output/result-part cache breakpoints
- **THEN** the wrapper output is an ordered array of `input_text` child strings with later children newline-prefixed and each selected breakpoint on its corresponding element
- **AND** multipart child result/output-level cache options do not cause wrapper-level breakpoints

#### Scenario: Error values survive unary and streaming continuation
- **WHEN** function, custom or applicable parallel children return error-text or error-json, including empty text, null, scalar or structured JSON
- **THEN** unary and streaming requests contain serialized objects with an error property preserving the value
- **AND** successful text/JSON, execution-denied and multipart outputs retain their distinct behavior
- **AND** active OpenAI/Azure cache hints wrap the serialized error while inactive namespace hints are ignored

#### Scenario: Error envelopes preserve HTML characters
- **WHEN** error-text or error-json contains `<`, `>` or `&`
- **THEN** the serialized error envelope preserves those characters without HTML escaping, matching the registered upstream JSON.stringify behavior

#### Scenario: Malformed Go error JSON retains the failure
- **WHEN** a Go tool result supplies nonempty malformed JSON bytes as error-json
- **THEN** conversion falls back to a JSON object with the original text as a string under error
- **AND** this Go adaptation preserves the failure signal without mutating the caller's bytes; nil and empty byte slices continue to serialize as null

### Requirement: Reasoning conversion

Assistant reasoning SHALL become reasoning items with encrypted_content and summary, or item_reference when store=true with an ID. Active conversation/previousResponseId SHALL skip reasoning with IDs. Reasoning parts of one assistant message sharing an item ID SHALL produce at most one input item. Missing IDs SHALL fall back to encrypted_content; store=false reasoning items without encrypted content SHALL be filtered from the request with one warning.

#### Scenario: Stored reasoning becomes item reference
- **WHEN** `store` is true and a reasoning part carries an item id
- **THEN** the request emits a single `item_reference` for that reasoning id

#### Scenario: Stored reasoning parts sharing an item id
- **WHEN** `store` is true and two reasoning parts of one assistant message carry item id `rs_1`
- **THEN** the request emits exactly one `item_reference` for `rs_1`

#### Scenario: Non-stored reasoning parts sharing an item id are merged
- **WHEN** `store` is false and two reasoning parts of one assistant message carry item id `rs_1` with summaries and encrypted content
- **THEN** the request emits one `reasoning` item for `rs_1` with both summaries in order and the last non-null encrypted content
- **AND** reasoning parts with different item ids still produce separate items

#### Scenario: Empty later reasoning part is skipped
- **WHEN** `store` is false and an empty reasoning part follows another part with the same item id
- **THEN** no summary entry is added for the empty part and an `other` warning is emitted

#### Scenario: Non-stored reasoning without encrypted content is dropped
- **WHEN** `store` is false and no reasoning part for an item supplies encrypted content
- **THEN** the reasoning item is omitted from the request
- **AND** a single `other` warning is emitted for the request, however many reasoning items or assistant messages are omitted

### Requirement: Request parameters and structured output
The provider SHALL map `temperature`, `topP`, and `maxOutputTokens` to the
Responses request, and emit `unsupported` warnings (without erroring) for
`topK`, `seed`, `presencePenalty`, `frequencyPenalty`, and `stopSequences`. For
`responseFormat` of type `json` it SHALL set `text.format` to a `json_schema`
format (honoring `strictJsonSchema`, name, description, normalized schema) or `json_object`
when no schema is provided.

#### Scenario: Unsupported sampling parameter warning
- **WHEN** `CallOptions` sets `seed`
- **THEN** the request omits a seed and an `unsupported` warning for `seed` is emitted

#### Scenario: JSON schema structured output
- **WHEN** `responseFormat` is `json` with a schema and name
- **THEN** the request `text.format` is a `json_schema` format carrying the normalized schema, name, and `strict` flag

### Requirement: Responses reasoning effort resolution

For generate and stream requests to reasoning models, a non-empty provider-option `reasoningEffort` SHALL take precedence over portable `CallOptions.Reasoning` and be sent unchanged, without catalog validation. An unset or provider-default portable effort SHALL omit the request effort when there is no override.

#### Scenario: Provider effort overrides portable reasoning
- **WHEN** a `gpt-6-astra` request sets `reasoningEffort: none` and portable reasoning `high`
- **THEN** the request sends effort `none` without a reasoning warning or a change to the caller's options
- **AND** the override does not enable non-reasoning sampling settings

### Requirement: Portable reasoning effort mapping

The provider SHALL preserve a supported portable effort. Otherwise it SHALL select the highest supported lower level, or the lowest supported higher level if there is no lower level, ordered from `minimal` through `max`. It SHALL select `none` only when requested and supported; unsupported `none` SHALL map to the lowest positive effort. A changed effort SHALL emit a `compatibility` warning for `reasoning` naming both levels.

#### Scenario: Portable effort rounds to a catalog level
- **WHEN** a `gpt-6-astra` request sets portable reasoning `none` without a provider override
- **THEN** it sends effort `low` and emits a `compatibility` warning for `reasoning` with details `reasoning "none" is not directly supported by this model. mapped to effort "low".`
- **AND** a `gpt-5` request for `xhigh` sends `high` with a corresponding warning

#### Scenario: No declared effort list
- **WHEN** a reasoning model with no declared effort list receives a portable level
- **THEN** the portable level passes without rounding
- **AND** an unlisted non-reasoning ID only emits reasoning settings when reasoning is explicitly forced

### Requirement: Responses catalog effort levels

Native Responses SHALL use the registered upstream per-ID language catalog: exact ID, then the same ID with one trailing YYYY-MM-DD suffix removed, then the generic reasoning or non-reasoning row. Every consumed capability SHALL match that row independently. Mantle SHALL retain its endpoint-specific classification and overrides; forced reasoning alone SHALL NOT enable native catalog capabilities.

#### Scenario: Listed model efforts
- **WHEN** a listed model or its dated snapshot resolves capabilities
- **THEN** it SHALL use that model's declared effort list, including o-series low/medium/high, GPT-5-pro high, GPT-5.2-pro and GPT-5.4-pro medium/high/xhigh, and chat-latest medium where declared

#### Scenario: Unlisted model fallback
- **WHEN** the model is an anchored o-series or GPT-5+ ID other than a major-only GPT chat variant
- **THEN** it SHALL use generic reasoning efforts low/medium/high/xhigh/max, configuration updates, async tools, flex and priority, with no sampling at none or legacy cache retention
- **AND** other unlisted IDs, including fine-tunes and proxy names, SHALL use the generic non-reasoning row

#### Scenario: Portable none maps to a supported effort
- **WHEN** o3-mini or o4-mini receives portable reasoning none
- **THEN** the request SHALL send low with the canonical compatibility warning

#### Scenario: Sol, Luna, and Terra retain non-reasoning controls
- **WHEN** gpt-6-sol, gpt-6-luna, or gpt-6.1-terra, including dated snapshots, receives effective effort none
- **THEN** it SHALL retain temperature, topP and logprobs without warnings
- **AND** at positive effort it SHALL omit those fields with unsupported warnings

#### Scenario: Mantle retains its endpoint behavior
- **WHEN** openai.gpt-6.1-terra receives portable none and sampling settings
- **THEN** it SHALL send none without rounding and omit temperature and topP with unsupported warnings

#### Scenario: Standard GPT-5 models
- **WHEN** a listed standard GPT-5 model or its dated snapshot resolves capabilities
- **THEN** it SHALL declare the row's efforts: GPT-5 minimal/low/medium/high, GPT-5.1 none/low/medium/high, GPT-5.2 through GPT-5.5 additionally xhigh, and GPT-5.6 additionally max
- **AND** unlisted GPT-5 minors SHALL use the generic reasoning row rather than extrapolating these lists

#### Scenario: GPT-6 and later models
- **WHEN** a listed GPT-6 model or an unlisted GPT-6+ reasoning model resolves capabilities
- **THEN** it SHALL support configuration updates and async calling, with the row's declared efforts
- **AND** gpt-6-sol, gpt-6-luna and gpt-6.1-terra and their dated snapshots SHALL additionally support none

#### Scenario: Only exact GPT-6 catalog exceptions support portable none
- **WHEN** a GPT-6+ reasoning model outside the listed none-capable rows and their dated snapshots, such as gpt-6.1-sol or gpt-6-luna-fast, receives portable none
- **THEN** it SHALL send low with the compatibility warning
- **AND** a Mantle-prefixed model SHALL retain its endpoint-specific effort and sampling behavior

### Requirement: OpenAI reasoning configuration update and explicit compaction trigger

The provider SHALL accept reasoningEffortUpdate none/low/medium/high/xhigh/max (others invalid) and optional compactionTrigger. Eligible catalog-supported standard-mode updates without automatic context management/truncation and with a model-supported effort SHALL prepend {"type":"configuration_update","reasoning":{"effort":<update>}} before converted prompt items. Request-level controls SHALL NOT mutate caller messages, change request effort, persist as conversation content or alter defaults.

#### Scenario: Independent update with previous response
- **WHEN** a `gpt-6-astra` request has `reasoningEffort: low`, `reasoningEffortUpdate: high`, `previousResponseId`, and a user prompt
- **THEN** input begins with the configuration update and then the converted user prompt, the top-level reasoning effort remains `low`, and `previous_response_id` is retained without warning

#### Scenario: Unsupported configuration update
- **WHEN** a GPT-5.6 request specifies `reasoningEffortUpdate: high`
- **THEN** no configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning is returned

#### Scenario: Update effort unsupported by the model
- **WHEN** a `gpt-6-astra` request specifies `reasoningEffortUpdate: none`
- **THEN** no request-level configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning lists the model's supported efforts
- **AND** the same update on `gpt-6-sol`, `gpt-6-luna`, or `gpt-6.1-terra` is prepended, subject to the same configuration requirements

#### Scenario: Incompatible update combinations
- **WHEN** a GPT-6 request specifies `reasoningEffortUpdate` together with `reasoningMode: pro`, a present automatic `contextManagement` value, or `truncation: auto`
- **THEN** no configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning explains the conflict

#### Scenario: Trigger follows stateless history and current prompt
- **WHEN** a generate or stream request contains compaction history, a user turn, and `compactionTrigger: true`, optionally with `reasoningEffortUpdate`
- **THEN** the trigger is the final Responses input item after all converted prompt items; any eligible update is first
- **AND** the input history and reused call options remain unchanged

#### Scenario: Disabled trigger retains existing request
- **WHEN** `compactionTrigger` is absent or false
- **THEN** the request contains no compaction-trigger item, including on pre-GPT-6 models

### Requirement: Message-level reasoning effort updates

A system message whose part options carry reasoningEffortUpdate SHALL emit a configuration update at its position regardless of systemMessageMode. Non-empty content, unsupported configuration or a model-unsupported effort SHALL fail before sending; invalid values SHALL fail as invalid. A request-level update matching the first item SHALL NOT be prepended. Adjacent updates after conversion SHALL fail.

#### Scenario: Positioned updates are retained
- **WHEN** a `gpt-6-astra` prompt contains empty system messages with updates `high` and `low` between user turns
- **THEN** the input carries both configuration updates at those positions and the request effort is unchanged

#### Scenario: Unsupported positioned update
- **WHEN** a positioned update has system text, targets a model without configuration-update support, conflicts with pro mode, context management or automatic truncation, or uses `none` on `gpt-6-astra`
- **THEN** the request fails with `provider.ErrUnsupportedFunctionality` and no HTTP request is sent

#### Scenario: Adjacent updates
- **WHEN** updates become adjacent through the prompt, request-level prepending, system-text removal or stored-reasoning filtering
- **THEN** the request fails with `provider.ErrUnsupportedFunctionality`

#### Scenario: Azure message options
- **WHEN** an Azure request system message has `azure` update options, only `openai` options, or an explicit empty `azure` object
- **THEN** the Azure value wins, the OpenAI value is the fallback, and the explicit empty object leaves an ordinary empty system message

### Requirement: Capability-gated async tools and round-trip metadata

Function-tool and namespaced-function options and openai.custom args SHALL accept tri-state async. True SHALL be included only with async capability, else omitted with unsupported warning naming the tool. False SHALL be retained on any model; absence SHALL omit it. Generate/stream calls SHALL carry present async (including false) in resolved OpenAI/Azure ProviderMetadata.

#### Scenario: Supported and unsupported function tools
- **WHEN** GPT-6 and GPT-5.6 each receive a function tool with `async: true`
- **THEN** only GPT-6 sends `async: true` and GPT-5.6 omits it with a tool-named `unsupported` warning

#### Scenario: Namespaced and custom tools
- **WHEN** namespaced function and `openai.custom` tools provide `async: true` on GPT-6 and on GPT-5.6
- **THEN** GPT-6 sends each async field on the appropriate nested or custom tool and GPT-5.6 omits each unsupported true with a tool-named warning

#### Scenario: False is distinct from absent
- **WHEN** a tool explicitly provides `async: false` on a non-GPT-6 model
- **THEN** `async: false` is sent without a capability warning; a tool without the setting omits it

#### Scenario: Invalid custom async setting fails locally
- **WHEN** an `openai.custom` tool provides a present `async` value that is not a JSON boolean
- **THEN** request preparation fails before sending an HTTP request

#### Scenario: Generate and stream metadata survives continuation
- **WHEN** non-streaming output or streaming added/done events describe a function or custom-tool call with an explicitly present `async` value and the call is continued with `store: false`
- **THEN** the emitted call and reconstructed next-request call retain the same namespaced async value and any existing item ID, namespace, and caller metadata
- **AND** an absent value stays absent; streamed done metadata wins over added metadata, or the added value is retained if done omits it

#### Scenario: Stored custom call remains a reference, function call remains inline
- **WHEN** stored async custom and ordinary function calls each have OpenAI item IDs and are continued
- **THEN** the custom call uses the existing stored-reference behavior without an extra reconstructed call
- **AND** the ordinary function call remains inline so its `function_call_output` can be matched by `call_id`

### Requirement: Programmatic denial remains a local unsupported continuation

Before HTTP, the provider SHALL reject execution-denied programmatic function results identified by result caller.type:program or a preceding assistant call with matching toolCallId and that caller. Direct denied results SHALL keep conversion; synthetic denied provider-executed assistant results SHALL stay omitted. Generate/stream orchestration SHALL preserve approval/denial semantics and sufficient caller metadata; no new async executor is introduced.

#### Scenario: Programmatic denial identified from assistant call
- **WHEN** a generate or stream continuation includes a programmatic assistant function call and a following `execution-denied` tool result with matching call ID but no result caller metadata
- **THEN** request preparation fails with an unsupported-functionality error and sends no HTTP request

#### Scenario: Programmatic denial identified from result
- **WHEN** the denied result carries OpenAI `caller.type: program` metadata
- **THEN** request preparation fails before an HTTP request even if the corresponding assistant call is not in the prompt

#### Scenario: Direct denied result remains supported
- **WHEN** a direct function-tool call has a denied result
- **THEN** continuation retains the existing `function_call_output` behavior and no programmatic-denial error occurs

#### Scenario: Provider-executed synthetic denial stays omitted
- **WHEN** a denied provider-executed result appears in assistant message history
- **THEN** no synthetic result item is sent as OpenAI conversation history

### Requirement: Model capability gating

Capabilities SHALL follow upstream getOpenAILanguageModelCapabilities model-ID matching. Reasoning models SHALL strip temperature/topP with unsupported warnings unless effective effort (last input update, else request effort) is none and non-reasoning parameters are supported. Non-reasoning models SHALL warn on reasoningEffort/reasoningSummary. Unsupported serviceTier flex/priority SHALL be stripped with warning.

#### Scenario: Temperature stripped on reasoning model
- **WHEN** the model is a reasoning model and `temperature` is set
- **THEN** the request omits `temperature` and emits an `unsupported` warning

#### Scenario: Non-reasoning parameter support
- **WHEN** capabilities are resolved for listed models, dated snapshots, unlisted IDs, and Mantle-prefixed IDs
- **THEN** only models whose catalog row explicitly enables sampling at reasoning effort none SHALL support non-reasoning parameters; GPT-5.2-pro, GPT-5.4-pro, chat-latest and generic reasoning rows SHALL NOT infer this capability from a version number

#### Scenario: Positive configuration update restricts sampling
- **WHEN** a `gpt-6-sol` request sets reasoning effort `none`, a positive `reasoningEffortUpdate`, temperature and topP
- **THEN** the request prepends the configuration update, keeps reasoning effort `none`, omits `temperature` and `top_p`, and emits `unsupported` warnings for them
- **AND** a positive request effort with a `none` update retains `temperature` and `top_p` without warnings

#### Scenario: Flex tier unsupported
- **WHEN** `serviceTier == flex` on a model that does not support flex processing
- **THEN** the request omits `service_tier` and emits an `unsupported` warning

### Requirement: Provider options

The provider SHALL parse typed openai options with provider.ResolveOption[OpenAIResponsesOptions] and apply configured request controls. conversation plus previousResponseId SHALL emit an unsupported warning.

#### Scenario: previousResponseId continuation
- **WHEN** the `openai` provider option `previousResponseId` is set
- **THEN** the request includes `previous_response_id` with that value

#### Scenario: Conversation and previousResponseId conflict
- **WHEN** both `conversation` and `previousResponseId` are set
- **THEN** an `unsupported` warning is emitted

#### Scenario: Logprobs auto-include
- **WHEN** the `logprobs` option is set to a positive number
- **THEN** the request `include` contains `message.output_text.logprobs` and `top_logprobs` is set

### Requirement: Tool preparation and tool choice

The provider SHALL prepare function declarations with normalized input/optional output schemas and supported provider IDs as Responses objects. Unknown declarations SHALL warn unsupported, not error. auto/none/required choice SHALL pass through as strings; tool choice SHALL use typed/object shape; present allowedTools SHALL override as allowed_tools when declarations exist.

#### Scenario: Function tool declaration
- **WHEN** a function tool is provided
- **THEN** the request `tools` contains a `function` declaration with name, description, and normalized parameters schema

#### Scenario: Web search tool auto-includes sources
- **WHEN** an `openai.web_search` or `openai.web_search_preview` provider tool is provided to a default OpenAI model without a per-call opt-out
- **THEN** the request `tools` contains the web-search tool and `include` contains `web_search_call.action.sources`

#### Scenario: Per-call opt-out and explicit true
- **WHEN** a web-search tool is supplied on an enabled OpenAI model and `includeWebSearchSources` is explicitly false
- **THEN** the request retains the web tool but does not automatically include `web_search_call.action.sources`
- **AND** when the per-call value is true instead, automatic inclusion remains enabled

#### Scenario: Model capability dominates per-call true
- **WHEN** a web-search tool is supplied on a model whose source-include capability is disabled and `includeWebSearchSources` is true or unset
- **THEN** the request retains the web tool but does not automatically include `web_search_call.action.sources`

#### Scenario: Explicit include survives automatic opt-out
- **WHEN** a caller explicitly lists `web_search_call.action.sources` in `include` while the per-call option or model capability disables automatic inclusion
- **THEN** the serialized request still contains the explicitly requested source include exactly once
- **AND** independent code-interpreter, logprobs and encrypted-reasoning includes remain governed by their own options

#### Scenario: No web-search tool
- **WHEN** no web-search tool is supplied, whether `includeWebSearchSources` is true or unset
- **THEN** the request does not automatically add `web_search_call.action.sources`

#### Scenario: allowedTools overrides tool choice
- **WHEN** tools are declared, `allowedTools` selects a function and `toolChoice` is also set
- **THEN** the request `tool_choice` is an `allowed_tools` choice containing `{type: "function", name: <selected name>}` and the supplied `auto` or `required` mode, defaulting to `auto` when absent

#### Scenario: Mixed kinds preserve order and duplicates
- **WHEN** the declarations include a function, web search, custom, and MCP server and `allowedTools` selects their names in mixed order with a duplicate
- **THEN** `tool_choice.tools` preserves every selected position using respectively `{type: "function", name: ...}`, `{type: "web_search"}`, `{type: "custom", name: ...}`, and `{type: "mcp", server_label: ...}` with no deduplication
- **AND** each other supported hosted declaration (`file_search`, `web_search_preview`, `image_generation`, `code_interpreter`, `computer`, `apply_patch`, `shell`, `local_shell`, `programmatic_tool_calling`) is represented by its type-only entry when selected

#### Scenario: Canonical alias and direct-name priority
- **WHEN** a declared provider tool named `search` has canonical name `web_search` and `allowedTools` selects `web_search`
- **THEN** its hosted `{type: "web_search"}` entry is selected
- **AND** if a direct function named `web_search` is also declared, that function is selected instead and an `unsupported` shadowing warning is emitted

#### Scenario: Equivalent canonical aliases are not ambiguous
- **WHEN** two `openai.web_search` declarations named `first_search` and `second_search` both have canonical alias `web_search`, and `allowedTools` selects `web_search`
- **THEN** the selection yields one `{type: "web_search"}` entry without an ambiguity warning

#### Scenario: Ambiguous alias and directly named MCP servers
- **WHEN** two MCP declarations named `alpha` and `beta` share canonical alias `mcp`, and the selection includes `mcp` and `beta`
- **THEN** `mcp` is warned and dropped as ambiguous, while `beta` is emitted as `{type: "mcp", server_label: <beta server label>}`

#### Scenario: Unsupported declared selections
- **WHEN** the selection contains a deferred or namespace-contained function or a `tool_search` declaration alongside a selectable function
- **THEN** each unsupported selection is warned and dropped, and the selectable function remains
- **AND** when only unsupported/ambiguous selections or no names are supplied, request preparation fails before HTTP with the dropped names in source order

#### Scenario: Unknown name remains a function entry
- **WHEN** tools are declared and an undeclared name is selected, whether alongside other names or alone
- **THEN** an `unsupported` warning identifies that name and the request still includes its mapped `{type: "function", name: ...}` entry

#### Scenario: No declared tools
- **WHEN** the call supplies no tool declarations and `allowedTools` or ordinary `toolChoice` is supplied
- **THEN** neither `tools` nor `tool_choice` is sent

#### Scenario: Caller inputs are unchanged
- **WHEN** the same tool declarations and allowed-tools option are reused across unary and streaming request construction
- **THEN** both generated requests have the same resolved choice and the caller's names, tools, and provider options remain unchanged

#### Scenario: Client-executed computer declaration and choice
- **WHEN** an `openai.computer` provider tool is provided and selected by name
- **THEN** the request includes `{type: "computer"}` in `tools` and `tool_choice`

#### Scenario: Ordinary forced shell choice
- **WHEN** an `openai.shell` provider tool is declared as `shell` or configured with alias `terminal` and ordinary `toolChoice` selects its canonical name or configured alias without `allowedTools`
- **THEN** both unary and streaming requests contain exactly `{"type":"function","name":"shell"}` as `tool_choice`
- **AND** the tool declaration remains a `shell` declaration

#### Scenario: Ordinary forced local-shell choice
- **WHEN** an `openai.local_shell` provider tool is declared as `local_shell` or configured with alias `localTerminal` and ordinary `toolChoice` selects its canonical name or configured alias without `allowedTools`
- **THEN** both unary and streaming requests contain exactly `{"type":"function","name":"local_shell"}` as `tool_choice`
- **AND** the tool declaration remains a `local_shell` declaration

#### Scenario: Ordinary forced tool-search choice
- **WHEN** an `openai.tool_search` provider tool is declared as `tool_search` or configured with alias `discover` and ordinary `toolChoice` selects its canonical name or configured alias without `allowedTools`
- **THEN** both unary and streaming requests contain exactly `{"type":"function","name":"tool_search"}` as `tool_choice`
- **AND** the tool declaration remains a `tool_search` declaration

#### Scenario: Ordinary forced hosted controls
- **WHEN** ordinary `toolChoice` selects a canonical name or configured alias for any of `code_interpreter`, `file_search`, `image_generation`, `web_search_preview`, `web_search`, `mcp`, `apply_patch`, `computer`, or `programmatic_tool_calling` without `allowedTools`
- **THEN** `tool_choice` is exactly `{type: <canonical name>}` without a function or custom `name` field

#### Scenario: Ordinary custom and function controls
- **WHEN** ordinary `toolChoice` selects a custom provider tool named `freeform` without `allowedTools`
- **THEN** `tool_choice` is exactly `{"type":"custom","name":"freeform"}`
- **AND** an ordinary function selection `getWeather` remains exactly `{"type":"function","name":"getWeather"}`
- **AND** an unmapped selection remains a function choice with the selected name unchanged

#### Scenario: Allowed shell choices remain declaration-aware
- **WHEN** `allowedTools` selects a declared `shell` or `local_shell` canonical name or configured alias and ordinary `toolChoice` is also supplied
- **THEN** the overriding `allowed_tools` choice still uses `{type: "shell"}` or `{type: "local_shell"}`, not the ordinary function fallback
- **AND** selecting a declared `tool_search` alongside a selectable function still warns and drops `tool_search`, preserving the function

### Requirement: Non-streaming response conversion

DoGenerate SHALL map Responses output to provider content: message text/annotation sources, reasoning summaries, function/custom calls, and built-in calls/results. Conversion SHALL map usage/finish reason, provider metadata (responseId, logprobs, serviceTier) and warnings. Shell/local-shell inputs SHALL preserve optional execution constraints, translating snake_case to camelCase for equivalent later-turn reconstruction.

#### Scenario: Generated output logprobs metadata
- **WHEN** logprobs are requested and output-text content returns token logprobs with top alternatives
- **THEN** `ProviderMetadata["openai"].logprobs` contains the content-part arrays in response order
- **AND** each token and top alternative preserves its `token` and `logprob` fields in order

#### Scenario: Generated empty logprobs array is retained
- **WHEN** logprobs are requested and output-text content returns an empty logprobs array
- **THEN** `ProviderMetadata["openai"].logprobs` contains an empty array entry for that content part

#### Scenario: Generated logprobs metadata is omitted
- **WHEN** logprobs were not requested or every output-text logprobs field is null or missing
- **THEN** `ProviderMetadata["openai"]` does not contain a `logprobs` field

#### Scenario: Text and url citation
- **WHEN** the response contains a `message` item with text and a `url_citation` annotation
- **THEN** the result contains a text content part and a `source` content part of type `url` whose `Title` is the annotation title and whose `Text` is empty

#### Scenario: Document annotations carry display titles
- **WHEN** the response contains `file_citation`, `container_file_citation` or `file_path` annotations
- **THEN** each `source` content part is of type `document` with `Title` and `Filename` taken from the annotation filename, or from the file id for `file_path`, alongside its media type and provider metadata
- **AND** no `source` content part carries its title in the `Text` field

#### Scenario: Provider-executed web search
- **WHEN** the response contains a `web_search_call` item
- **THEN** the result contains a tool-call and a tool-result content part with `ProviderExecuted` set

#### Scenario: MCP approval request
- **WHEN** the response contains an `mcp_approval_request` item
- **THEN** the result contains a provider-executed dynamic tool-call and a `tool-approval-request` content part

#### Scenario: Shell execution options survive response conversion
- **WHEN** a shell or local-shell response call contains timeout, output-length, user, working-directory, or environment fields
- **THEN** the generated tool-call input preserves every present field in provider content naming
- **AND** converting that content on a later turn produces equivalent Responses request fields

#### Scenario: Finish reason with function call
- **WHEN** the response has no incomplete reason but contains a function call
- **THEN** the unified finish reason is `tool-calls`

#### Scenario: Client-executed computer call
- **WHEN** a `computer_call` contains `call_id`
- **THEN** the result contains a client-executed `computer` tool call keyed by `call_id`, with mapped actions, safety checks, status, and the response item id in provider metadata

#### Scenario: Legacy computer call
- **WHEN** a `computer_call` does not contain `call_id`
- **THEN** the result preserves the provider-executed `computer_use` call and status result

#### Scenario: Missing Responses output
- **WHEN** a successful non-streaming response omits or nulls `output`
- **THEN** the provider returns a non-retryable status-500 `APICallError` naming any incomplete reason

### Requirement: Computer call history conversion

The provider SHALL round-trip client-executed computer calls using stored item references when enabled, expanded `computer_call` items when storage is disabled, and `computer_call_output` items for screenshot results and acknowledged safety checks.

#### Scenario: Stored computer call
- **WHEN** a computer tool call has an OpenAI item id and storage is enabled
- **THEN** assistant history uses an `item_reference` while its result uses `computer_call_output` keyed by `call_id`

#### Scenario: Stateless computer screenshot
- **WHEN** storage is disabled and a computer result contains a screenshot URL or file id
- **THEN** the request includes the expanded actions and a `computer_call_output` preserving screenshot detail and acknowledged safety checks

### Requirement: Streaming response conversion

DoStream SHALL consume the Responses SSE stream statefully and emit provider.StreamParts with upstream ordering. Unknown events SHALL NOT error. Message lifecycle SHALL carry phase and annotations; function input SHALL finish before tool-call emission, and provider-executed tool lifecycle parts SHALL carry ProviderExecuted.

#### Scenario: Stream finish with logprobs
- **WHEN** logprobs are requested and output-text delta events return token logprobs with top alternatives
- **THEN** the final `PartFinish` contains `ProviderMetadata["openai"].logprobs`
- **AND** its outer arrays preserve delta order while each array preserves token and top-alternative order
- **AND** entries contain `token`, `logprob`, and `top_logprobs` fields without provider-only byte arrays

#### Scenario: Stream empty logprobs array is retained
- **WHEN** logprobs are requested and an output-text delta returns an empty logprobs array
- **THEN** the final `PartFinish` logprobs metadata contains an empty array entry for that delta

#### Scenario: Stream logprobs metadata is omitted
- **WHEN** logprobs were not requested or every output-text delta logprobs field is null or missing
- **THEN** the final `PartFinish` provider metadata does not contain a `logprobs` field

#### Scenario: Text streaming lifecycle
- **WHEN** the stream contains message added, two `output_text.delta` events, and message done
- **THEN** the parts are text-start, text-delta, text-delta, text-end in order

#### Scenario: Function call streaming
- **WHEN** the stream contains a function_call `output_item.added`, arguments deltas, and `output_item.done`
- **THEN** the parts are tool-input-start, tool-input-delta(s), tool-input-end, tool-call in order

#### Scenario: Computer call streaming
- **WHEN** a client-executed `computer_call` is added and completed
- **THEN** the parts are tool-input-start, a full mapped tool-input-delta, tool-input-end, and a client-executed tool-call keyed by `call_id`

#### Scenario: Web search streaming emits provider-executed call eagerly
- **WHEN** a `web_search_call` `output_item.added` event arrives
- **THEN** tool-input-start, tool-input-end, and a provider-executed tool-call are emitted before the result

#### Scenario: Unknown event is ignored
- **WHEN** an unrecognized SSE event type arrives
- **THEN** no error part is emitted and the stream continues

#### Scenario: Stream finish with usage
- **WHEN** a `response.completed` event arrives with usage
- **THEN** a finish part is emitted carrying mapped usage and the finish reason

### Requirement: Usage conversion
The provider SHALL convert Responses usage to `provider.Usage`: input tokens
total/noCache/cacheRead derived from `input_tokens` and
`input_tokens_details.cached_tokens`; output tokens total/text/reasoning derived
from `output_tokens` and `output_tokens_details.reasoning_tokens`; with the raw
usage retained.

#### Scenario: Cached and reasoning token split
- **WHEN** usage reports `input_tokens=100`, `cached_tokens=30`, `output_tokens=50`, `reasoning_tokens=20`
- **THEN** input noCache is 70, cacheRead is 30, output text is 30, output reasoning is 20

### Requirement: Error mapping

The provider SHALL translate OpenAI SDK API errors into `provider.APICallError` carrying the message, URL, request body, status code, response headers, raw body, retryability, and parsed structured error data. Setup API errors SHALL return directly; errors while reading a handed-off stream SHALL be emitted as `PartError` carrying an `APICallError`. Construction and conversion SHALL never panic across the API boundary.

#### Scenario: API error in DoGenerate
- **WHEN** the API returns a 400 error body
- **THEN** `DoGenerate` returns a `provider.APICallError` with status 400 and the parsed error data

#### Scenario: API error opening a stream
- **WHEN** the API returns an HTTP error status instead of a stream
- **THEN** `DoStream` returns an `APICallError` without a stream

#### Scenario: API error during streaming
- **WHEN** a classified API error is read after handoff
- **THEN** the stream emits a `PartError` carrying an `APICallError`

### Requirement: Internal parallel function wrappers
The provider SHALL expand an undeclared function named parallel only when its
nonempty tool_uses array contains object parameters and functions-prefixed
recipients that are all declared function tools. Expansion SHALL be atomic and
preserve original wrapper identity and child index/count in provider metadata.
Streaming SHALL buffer
wrapper input until it can emit child input lifecycles; unexpandable wrappers
SHALL retain their original input deltas and call identity.

#### Scenario: Valid wrapper expands
- **WHEN** a wrapper references two declared function tools
- **THEN** generate returns two tool calls and stream emits each child's start/delta/end/call sequence
- **AND** IDs are the wrapper call ID suffixed with the zero-based child index

#### Scenario: Declared or invalid wrapper stays a normal call
- **WHEN** parallel is itself a declared function or any nested recipient/parameters are invalid
- **THEN** the original function call is retained without partial child execution

#### Scenario: Wrapper input ends before its final item
- **WHEN** a suppressed parallel wrapper reaches EOF without a valid final item
- **THEN** its original start and buffered deltas are flushed in output-index order before any finish
- **AND** no completed tool call or input-end is invented

#### Scenario: Stateful scalar results are grouped
- **WHEN** every child result has matching wrapper metadata and unique indexes in a conversation or previous-response continuation
- **THEN** one wrapper output contains child outputs in index order
- **AND** conversations omit the existing wrapper call while previous-response chains reconstruct it
- **AND** incomplete or conflicting groups remain ordinary child results

### Requirement: Parallel wrapper input is retained once
Only the first expanded child SHALL carry the original wrapper input in its
provider metadata, so streamed and persisted siblings do not repeat it. Result
grouping SHALL accept the input from any one child or from several identical
copies.

#### Scenario: Grouping uses the retained wrapper input
- **WHEN** a complete group's wrapper input appears on one child, or on several children as in older histories
- **THEN** results are grouped and a previous-response chain reconstructs the wrapper call from that input, in any result order
- **AND** a group with no child carrying the input, or with children carrying different inputs, remains ordinary child results

### Requirement: Recoverable malformed Responses stream events

Malformed JSON SSE SHALL emit nonretryable error without discarding later decodable events. Transport/setup SHALL retain preflight error classification during lookahead. At most one finish SHALL follow pending-input flush. Malformed-frame error SHALL survive completed/incomplete responses with their usage/metadata. SDK transport/auth SHALL stay in control, but the adapter SHALL own bounded framing and streaming response-body cleanup.

#### Scenario: Malformed events surround valid output
- **WHEN** malformed JSON occurs before and after valid tool or text events
- **THEN** errors and valid output retain their order through one HTTP request
- **AND** subsequent valid events remain visible
- **AND** the final finish reason is error, including when malformed data follows a completion event

#### Scenario: Provider bypasses registered SDK framing decoders
- **WHEN** an SDK client has a custom decoder registered and hands an SSE response body off to the provider
- **THEN** the provider SHALL decode standard SSE within the Responses limit without invoking a vendor-registered framing decoder
- **AND** the provider SHALL close the same response body once on completion, cancellation, or failure

### Requirement: Apply-patch calls contribute tool finish reasons
Client-executed apply-patch calls SHALL contribute to tool-calls finish mapping in
both generate and completed stream calls.

#### Scenario: Completed patch call finishes
- **WHEN** a response contains a completed local apply-patch call
- **THEN** its unified finish reason is tool-calls rather than stop

### Requirement: OpenAI Responses schema normalization

Before DoGenerate/DoStream, the provider SHALL normalize JSON response and function input/optional output schemas, including namespaced functions, regardless of strict setting, without mutating caller data. Normalization SHALL remove string-schema propertyNames and regex lookaround patterns, unwrap nested singleton references, and expand resolvable local root singleton references. Unsupported property-name schemas SHALL fail before HTTP.

#### Scenario: Recursive string property names are removed
- **WHEN** a schema contains string-schema `propertyNames` in nested `properties`, `patternProperties`, `additionalProperties`, `additionalItems`, `items`, `contains`, `not`, `allOf`, `anyOf`, `oneOf`, `definitions`, `$defs`, schema-valued `dependencies`, or `if`/`then`/`else`
- **THEN** the request omits each such `propertyNames` and preserves the other schema keywords and values, including boolean subschemas, boolean `additionalProperties`, and string-array `dependencies`
- **AND** exactly one `compatibility` warning is returned for that schema even if multiple nodes have `propertyNames`
- **AND** the caller's schema remains unchanged

#### Scenario: Null optional schemas are absent
- **WHEN** a JSON response format has `schema: null` or a regular or namespaced function tool has `outputSchema: null`
- **THEN** the response uses `json_object` or the function tool omits `output_schema`, respectively, without a schema warning or error on either generate or stream

#### Scenario: Both input and output function schemas need normalization
- **WHEN** a regular or namespaced function tool contains a string `propertyNames` schema in both its input and optional output schemas
- **THEN** the request contains normalized `parameters` and `output_schema` and returns one `compatibility` warning for each affected schema

#### Scenario: Null property names are removed without warning
- **WHEN** a JSON response or function-tool schema contains `propertyNames: null`, including in a nested schema
- **THEN** the request omits that `propertyNames` keyword without a normalization compatibility warning and the caller's schema remains unchanged

#### Scenario: Untyped property names are treated as string schemas
- **WHEN** a JSON response or function-tool schema contains an object `propertyNames` schema without a `type`, including in a nested schema
- **THEN** the request omits that `propertyNames` keyword and returns the single `compatibility` warning for that schema

#### Scenario: Unsupported property name schemas fail locally
- **WHEN** a JSON response schema or regular or namespaced function input or optional output schema contains a boolean or non-string-schema, non-null `propertyNames` value, including in a nested schema
- **THEN** request preparation returns an error identifying unsupported `propertyNames` and sends no HTTP request

#### Scenario: Function tools default to non-strict requests
- **WHEN** a function tool has no explicit strict setting, including inside a namespace or with programmatic tool options
- **THEN** its Responses request contains `strict: false`; explicit true and false values remain unchanged

#### Scenario: Generate and stream agree with strict disabled
- **WHEN** equivalent response and function-tool schemas are submitted through `DoGenerate` and `DoStream`, including with `strictJsonSchema` false
- **THEN** their requests contain the same normalized schema payloads and compatible warnings, with the requested `strict` setting unchanged
- **AND** neither call changes the caller-owned schema data

#### Scenario: Regex lookaround patterns are removed recursively
- **WHEN** a response or function schema contains `pattern` values using positive or negative lookahead or lookbehind at any schema node traversed by property-name normalization
- **THEN** those patterns are removed while other constraints, including `type` and `format`, are preserved
- **AND** exactly one `compatibility` warning with feature `JSON Schema pattern with regex lookaround` and details `OpenAI does not support regex lookaround in JSON Schema patterns. The pattern was removed before sending the schema, so OpenAI will not enforce that constraint.` is returned per affected schema
- **AND** any property-name warning precedes the lookaround warning, and patterns inside removed `propertyNames` do not cause an additional warning

#### Scenario: Literal lookaround-like text is preserved
- **WHEN** a pattern contains escaped literal lookaround-like text or such text inside a character class, but no actual lookaround
- **THEN** the pattern is preserved without a lookaround compatibility warning
- **AND** normalization does not treat `patternProperties` keys, examples, or default values as schema `pattern` keywords

#### Scenario: Nested singleton references are unwrapped
- **WHEN** a nested schema has exactly one `allOf` member that, after recursive normalization, contains only a string `$ref`
- **THEN** `allOf` is replaced by that direct `$ref`, preserving sibling keywords and overriding any sibling `$ref`, without a compatibility warning
- **AND** nested references need not resolve locally to be unwrapped

#### Scenario: Local root singleton references are expanded
- **WHEN** the schema root has exactly one `allOf` member containing only a string `$ref` resolving to an object schema under its `definitions` or `$defs`
- **THEN** the normalized definition is expanded at the root, JSON-pointer name escapes `~1` and `~0` are decoded, and root sibling keywords take precedence
- **AND** the root `allOf` wrapper is removed, definitions are retained, and nested recursive references remain direct `$ref` values

#### Scenario: Other reference and intersection schemas are preserved
- **WHEN** a root singleton reference is unresolved, external, outside `definitions`/`$defs`, or points to a boolean schema; or an `allOf` contains multiple members, a non-reference member, or a reference with sibling keywords
- **THEN** the reference or intersection wrapper is preserved while its subschemas are still normalized
- **AND** a direct root `$ref` is not expanded

#### Scenario: Unaffected schemas remain unchanged
- **WHEN** the response or function schema contains no `propertyNames`, lookaround `pattern`, or rewritable singleton `allOf` reference, including schemas with boolean subschemas and `additionalProperties: false`
- **THEN** the request preserves the schema without a normalization compatibility warning

### Requirement: OpenAI client and request-option ownership

The API-key constructor SHALL create a standard OpenAI client with the supplied key and default Provider() "openai". The preconfigured-client constructor SHALL preserve provider-owned client configuration. Both SHALL accept `WithRequestOptions` with `github.com/openai/openai-go/v4/option.RequestOption` for model request options and `WithProviderName` for integrations overriding `Provider()`.

#### Scenario: OpenAI client and request-option ownership

- **WHEN** a configured client is supplied with a custom provider name and model request options
- **THEN** calls SHALL retain configured endpoint/authentication/headers/retries/transport, apply request options and report the overridden identity

### Requirement: Native OpenAI credential transport

The native OpenAI provider SHALL retain the official SDK's authenticated transport guard and SHALL NOT enable a plaintext or loopback exception on behalf of callers. With default authenticated transport, a plaintext base URL SHALL fail before a request reaches the endpoint. HTTPS SHALL retain normal certificate verification.

#### Scenario: Authenticated plaintext override
- **WHEN** a native API-key model generates or streams with an `http://` base URL and default authenticated transport
- **THEN** the call SHALL fail before any request or credential reaches the destination, including on loopback

#### Scenario: Untrusted certificate
- **WHEN** a native API-key model calls an HTTPS endpoint whose certificate is not trusted by its HTTP client
- **THEN** the call SHALL fail without delivering credentials to the HTTP handler

### Requirement: OpenAI custom identity namespace resolution

Custom identities SHALL resolve options/metadata namespace once: azure if identity contains "azure", otherwise openai, stable across calls. Azure models SHALL fall back to openai call options if Azure options are absent. Default openai construction SHALL retain per-call OpenAI-first/Azure-fallback resolution. Empty name override SHALL retain default identity and behavior.

#### Scenario: OpenAI custom identity namespace resolution

- **WHEN** a custom Azure identity continues an item without top-level Azure options
- **THEN** Azure item metadata SHALL still resolve under azure; openai call options SHALL apply when Azure options are absent

### Requirement: OpenAI stored tool-call eligibility

With store=true and an item ID, eligible provider-defined/executed calls SHALL use item_reference rather than resend, except previousResponseId skipping. Ordinary client-executed function calls SHALL stay inline even with stored IDs so function_call_output pairs by call_id.

#### Scenario: OpenAI stored tool-call eligibility

- **WHEN** stored ordinary and hosted calls are continued with their outputs
- **THEN** ordinary function_call SHALL stay inline with its paired call_id; eligible hosted items SHALL reference their stored IDs unless previousResponseId requires skipping

### Requirement: OpenAI hosted and client provider history taxonomy

Subsequent assistant provider-executed calls/results SHALL retain Responses taxonomy and identity. Stored hosted items SHALL use their item IDs as references; nonstored hosted items SHALL be omitted or reconstructed per upstream tool-specific behavior. Client provider tools SHALL retain native call/output types with matching call_id. Execution-denied assistant results SHALL be omitted when no corresponding OpenAI item exists.

#### Scenario: OpenAI hosted and client provider history taxonomy

- **WHEN** stateless hosted history and a client shell call/output are supplied
- **THEN** hosted items SHALL follow their taxonomy-specific omission/reconstruction; shell SHALL retain native paired types and call_id, and synthetic unmatched denied assistant results SHALL be omitted

#### Scenario: Replay a web search without storage

- **WHEN** storage is disabled, there is no active conversation, and an assistant result named `web_search` or `web_search_preview` (including configured aliases) is not a synthetic execution denial and has JSON output with a valid action and valid sources if present
- **THEN** the request SHALL contain one `web_search_call` with status `completed`, using the result's item ID from the active provider options namespace or its tool-call ID if the item ID is absent or null
- **AND** `search` SHALL retain optional `query` and `queries` and place any URL or API sources supplied in that JSON output under the native action; `openPage` and `findInPage` SHALL become `open_page` and `find_in_page`, preserving absent and null URL or pattern fields where applicable

#### Scenario: Omit an unreplayable web search

- **WHEN** storage is disabled, there is no active conversation, and a web-search result other than a synthetic execution denial has missing or invalid action data, invalid sources, or a non-JSON output
- **THEN** the adapter SHALL omit the item and retain the existing warning that the tool's results are not sent when storage is disabled

#### Scenario: Keep stored references for web search

- **WHEN** storage is enabled, there is no active conversation, and the web-search result is not a synthetic execution denial
- **THEN** the adapter SHALL reference the web-search result's item ID or fall back to its tool-call ID, without requiring a replayable action

#### Scenario: Skip web-search results already in a conversation or denied

- **WHEN** there is an active conversation or the web-search result is a synthetic execution denial, including a JSON output with `"type": "execution-denied"`
- **THEN** the adapter SHALL omit the result without a replay warning

### Requirement: OpenAI additional tools from function result history

A tool-role function result SHALL use its part-level `additionalTools` list to select registered tools. When at least one tool resolves, it SHALL emit one developer `additional_tools` item immediately after its `function_call_output`. Typed and raw options SHALL behave alike. Replay SHALL NOT change request-level tools or local execution eligibility.

#### Scenario: Active part namespace controls replay

- **WHEN** an Azure request has result-part options in both namespaces
- **THEN** an Azure list SHALL take precedence, including an explicitly empty list
- **AND** the OpenAI list SHALL be used only when that field is absent in the active namespace, including when the active namespace value itself is null

#### Scenario: Grouped parallel results preserve child positions

- **WHEN** a conversation or previous-response continuation groups a complete parallel result set
- **THEN** the single wrapper output SHALL be followed by one item for each child list that resolves to at least one definition, in child-index order
- **AND** later occurrences of those child parts SHALL NOT emit duplicate items

#### Scenario: Definitions have the result-history shape

- **WHEN** a participating result supplies definitions
- **THEN** the list SHALL accept function definitions with nonempty names and object parameters, custom definitions with nonempty names and optional text or regex/lark grammar formats, and namespace definitions with nonempty names, string descriptions and nonempty function-only child lists
- **AND** malformed definitions, unknown definition or format fields, and null lists SHALL fail locally before HTTP
- **AND** unrelated namespace fields SHALL NOT be validated by this option

#### Scenario: History selects but does not redefine tools

- **WHEN** a result selects a function, custom tool, or namespace registered by type and name for the current request
- **THEN** the adapter SHALL send the registered schema, description, and applicable flags or custom format, not the values supplied in history
- **AND** a namespace SHALL only contain eligible requested members, ordered as registered
- **AND** duplicate resolved definitions within the same item SHALL be emitted once

#### Scenario: Replay cannot expand the allowed tool set

- **WHEN** history selects a tool or namespace member that is unregistered, excluded by the requested `allowedTools` names, or restricted to particular callers
- **THEN** the adapter SHALL omit that selection, including omitting an entire namespace when `allowedTools` restricts the request
- **AND** it SHALL apply the request's tool-name mapping to the requested `allowedTools` names before checking standalone replay entries, independently of top-level tool-choice preparation
- **AND** it SHALL warn without emitting the omitted definition; unregistered names SHALL be reported together in a bounded warning
- **AND** conflicting function `strict` or `defer_loading` settings in history SHALL produce a warning and keep the registered values

#### Scenario: Other history paths do not apply the option

- **WHEN** the history converter emits a native non-function output, replays an assistant result, or skips an approval-linked denial
- **THEN** it SHALL NOT emit additional tools for that part
- **AND** it SHALL NOT read this option from an output's provider options

### Requirement: OpenAI scalar result breakpoint precedence

Scalar output-level cache breakpoints SHALL precede tool-result-part breakpoints in the active OpenAI/Azure namespace. Content-array output SHALL instead preserve ordered input_text/input_image/input_file elements and take cache breakpoints from each element, not result/output-level scalar options.

#### Scenario: OpenAI scalar result breakpoint precedence

- **WHEN** multipart output has element cache hints and conflicting result/output scalar hints
- **THEN** typed elements SHALL retain order and only their own active-namespace hints; scalar output SHALL choose output-level before result-part hints

### Requirement: OpenAI custom uploaded-reference boundary

Custom multipart uploaded references SHALL be omitted with warning `unsupported custom tool content part type: file with data type: reference`. The provider SHALL NOT claim or emit custom-output file_id support under the registered baseline.

#### Scenario: OpenAI custom uploaded-reference boundary

- **WHEN** a custom result mixes text and an uploaded file reference
- **THEN** text SHALL survive while the reference is dropped with the specified warning and no file_id

### Requirement: OpenAI parallel child cache-breakpoint placement

Selected scalar child output/result-part breakpoints SHALL produce ordered input_text wrapper elements, newline-prefixed after the first and carrying only the corresponding child breakpoint. Multipart child-level scalar breakpoints SHALL NOT apply; element breakpoints SHALL survive within serialized JSON.

#### Scenario: OpenAI parallel child cache-breakpoint placement

- **WHEN** a parallel group mixes a scalar child with a selected breakpoint and a multipart child with scalar and element hints
- **THEN** wrapper input_text elements SHALL preserve child order/newlines; multipart JSON SHALL retain only its per-element hints

### Requirement: OpenAI GPT-6 unsupported request fields

Models whose catalog row requires non-reasoning for logprobs SHALL omit requested logprobs and the message.output_text.logprobs include with the canonical unsupported warning unless effective effort is none and the row supports non-reasoning sampling. Legacy promptCacheRetention SHALL be controlled independently by the row's retention capability, with the canonical unsupported warning when omitted.

#### Scenario: Independent configuration and retention support
- **WHEN** gpt-5.6 receives reasoningEffortUpdate high and promptCacheRetention 24h
- **THEN** it SHALL retain both the configuration update and cache retention
- **AND** gpt-6-sol and unlisted reasoning IDs SHALL omit legacy retention with the canonical unsupported warning

#### Scenario: Generic reasoning logprobs restriction
- **WHEN** gpt-5.99 or o99 receives logprobs and its include at positive effort
- **THEN** both SHALL be omitted with the canonical unsupported logprobs warning

#### Scenario: Mantle retention remains accepted
- **WHEN** a Mantle-prefixed model requests legacy prompt cache retention
- **THEN** it SHALL retain the existing endpoint behavior independently of native catalog rows

#### Scenario: OpenAI GPT-6 unsupported request fields
- **WHEN** a GPT-6 reasoning model at effective effort low requests logprobs, its include and legacy promptCacheRetention
- **THEN** it SHALL omit all three with canonical unsupported warnings
- **AND** listed GPT-5 models and Mantle-prefixed models SHALL retain their existing legacy retention behavior

### Requirement: OpenAI Mantle capability ownership

Mantle-prefixed variants SHALL retain endpoint-specific overrides. Enabling new GPT-6 capability flags there SHALL require separate endpoint-owner verification, not inference from an OpenAI-like model ID.

#### Scenario: OpenAI Mantle capability ownership

- **WHEN** a Mantle-prefixed model has a GPT-6-like ID without endpoint-owner verification
- **THEN** existing endpoint capability overrides SHALL remain unchanged

### Requirement: OpenAI configuration-update rejection conditions

Unsupported models SHALL omit updates with unsupported reasoningEffortUpdate warning saying only GPT-6+ support it. reasoningMode:pro, present contextManagement (even []), or truncation:auto SHALL omit updates with unsupported warning explaining standard mode/no automatic compaction or truncation.

#### Scenario: OpenAI configuration-update rejection conditions

- **WHEN** GPT-6 supplies reasoningEffortUpdate with an explicitly empty contextManagement list
- **THEN** the update SHALL be omitted with the conflict warning, just as for pro mode or automatic truncation

### Requirement: OpenAI explicit compaction trigger placement

compactionTrigger:true SHALL append {"type":"compaction_trigger"} after all converted prompt items on any model; absent/false SHALL NOT append it. It SHALL NOT mutate caller messages, change request effort, persist as conversation content or alter default requests.

#### Scenario: OpenAI explicit compaction trigger placement

- **WHEN** a pre-GPT-6 request enables compactionTrigger after stateless history and a user prompt
- **THEN** the trigger SHALL be last without altering caller history or request-level effort

### Requirement: OpenAI async streaming metadata precedence

Stream output_item.done async SHALL override output_item.added; when done omits it, explicitly present added async SHALL be retained. Absent values SHALL remain absent.

#### Scenario: OpenAI async streaming metadata precedence

- **WHEN** added carries async:true and done carries async:false, or omits async
- **THEN** call metadata SHALL use false in the former case and retain true in the latter

### Requirement: OpenAI async continuation boundaries

Reconstructed nonstored assistant function/custom calls SHALL retain present async. Stored provider-defined custom calls SHALL retain item-reference behavior; ordinary functions SHALL remain inline for call_id/output pairing.

#### Scenario: OpenAI async continuation boundaries

- **WHEN** stored async custom and ordinary function calls have item IDs
- **THEN** custom SHALL reference its item without extra reconstruction, while ordinary function SHALL stay inline; nonstored reconstruction SHALL retain present async

### Requirement: OpenAI continuation and reasoning option projection

Options SHALL apply previousResponseId, conversation, instructions, reasoningEffort, reasoningSummary, truncation, store, metadata, include, maxToolCalls and parallelToolCalls.

#### Scenario: OpenAI continuation and reasoning option projection

- **WHEN** typed options set previousResponseId:"resp_1", instructions:"Answer briefly" and store:false
- **THEN** the request SHALL retain previous_response_id:"resp_1", instructions:"Answer briefly" and store:false; adding conversation SHALL emit the existing unsupported conflict warning

### Requirement: OpenAI service and output option projection

Options SHALL apply serviceTier, textVerbosity, user, logprobs, strictJsonSchema, systemMessageMode, forceReasoning, allowedTools, promptCacheKey, promptCacheRetention, safetyIdentifier, passThroughUnsupportedFiles and contextManagement.

#### Scenario: OpenAI service and output option projection

- **WHEN** a typed call configures positive logprobs, text verbosity and prompt cache settings
- **THEN** configured values SHALL apply, including automatic logprobs include and top_logprobs, subject to existing model capability gates

### Requirement: OpenAI supported provider-tool declarations

Supported IDs SHALL be openai.web_search, openai.web_search_preview, openai.code_interpreter, openai.file_search, openai.image_generation, openai.local_shell, openai.shell, openai.apply_patch, openai.computer, openai.mcp, openai.tool_search, openai.programmatic_tool_calling and openai.custom, converted to corresponding Responses tool objects.

#### Scenario: OpenAI supported provider-tool declarations

- **WHEN** openai.code_interpreter and openai.file_search are declared with configured names runCode and searchFiles
- **THEN** tools SHALL contain code_interpreter and file_search declarations with their corresponding bidirectional name mappings retained

### Requirement: Code interpreter auto-container controls

The Responses adapter SHALL accept optional `memoryLimit` and `networkPolicy` in `openai.code_interpreter` auto-container arguments. It SHALL keep omitted containers in auto mode and preserve named containers and supplied file IDs.

#### Scenario: Configure auto-container resources

- **WHEN** an auto container specifies a memory limit of `1g`, `4g`, `16g`, or `64g`
- **THEN** the tool declaration SHALL emit `memory_limit` with that value
- **AND** a supplied disabled policy SHALL emit `network_policy: {"type":"disabled"}`
- **AND** a supplied allowlist policy SHALL emit `allowed_domains` and, only when provided, `domain_secrets`
- **AND** explicitly supplied empty arrays SHALL be preserved

#### Scenario: Reject malformed container controls

- **WHEN** a provided container or supported control is malformed, a memory tier or policy discriminator is unknown, an allowlist lacks its domain array, or a domain secret lacks a string domain, name, or value
- **THEN** both unary and streaming calls SHALL reject the request before HTTP without including argument values in the error

### Requirement: Secure MCP tunnel addressing

The Responses adapter SHALL accept `tunnelId` in `openai.mcp` arguments and emit it as `tunnel_id`. It SHALL require a string target and SHALL NOT require mutual exclusion between the legacy `serverUrl` and `connectorId` arguments.

#### Scenario: Project a tunnel and preserve MCP configuration

- **WHEN** an MCP declaration has a tunnel ID and no server URL or connector ID
- **THEN** the request SHALL emit only `tunnel_id` for addressing
- **AND** existing approval rules, filters, and credentials SHALL retain their request semantics

#### Scenario: Validate target presence and combinations

- **WHEN** no MCP target is present, a provided target is not a string, or a tunnel is combined with either legacy target
- **THEN** the adapter SHALL reject the request before HTTP without including argument values
- **AND** an explicitly supplied string, including an empty string, SHALL count as present

#### Scenario: Validate a tunnel approval policy

- **WHEN** a tunneled MCP declaration omits `requireApproval` or supplies an object with no recognized `never` field
- **THEN** the declaration SHALL send `require_approval: "never"`
- **AND** explicit `"always"` and `"never"` SHALL be sent unchanged
- **AND** a supplied `never` object SHALL be sent as an object, mapping any `toolNames` string array to `tool_names` and preserving empty objects and arrays
- **AND** additive object fields SHALL be ignored

#### Scenario: Reject a malformed tunnel approval policy

- **WHEN** a tunneled MCP declaration supplies a malformed approval policy, including explicit null, an unsupported string, or an invalid value in a recognized field
- **THEN** unary and streaming calls SHALL reject it before HTTP without including argument values in the error
- **AND** this validation SHALL NOT change the legacy URL or connector declaration paths

### Requirement: Credential-safe hosted-tool diagnostics

The adapter SHALL transmit configured code interpreter and Secure MCP credentials unchanged. On requests bearing these credentials, it SHALL omit raw captures, provider finish metadata, and untrusted API error details while retaining normalized outcomes, numeric usage, HTTP status, retryability, and validated retry hints. The SDK logger SHALL omit the credential fields from captured tool arguments before invoking its redactor.

#### Scenario: Provider failure echoes a tool credential

- **WHEN** HTTP, unary response, or stream failure diagnostics echo a credential from these hosted tool declarations
- **THEN** API errors, response headers, raw stream parts, and finish diagnostics SHALL NOT expose the echoed value
- **AND** requests lacking these credential fields SHALL keep their existing diagnostics

#### Scenario: Request options add credential-bearing declarations

- **WHEN** SDK request options add a supported credential-bearing declaration to the captured outgoing JSON body
- **THEN** the same diagnostic protection SHALL apply

### Requirement: OpenAI ordinary forced-choice classification

Without allowedTools, ordinary forced choices SHALL resolve configured aliases to canonical names. Hosted type-only choices SHALL be exactly code_interpreter, file_search, image_generation, web_search_preview, web_search, mcp, apply_patch, computer, programmatic_tool_calling. Named custom tools SHALL use {type:"custom",name:<custom name>}; others SHALL use {type:"function",name:<resolved name>}, including shell/local_shell/tool_search; unmapped spelling SHALL remain.

#### Scenario: OpenAI ordinary forced-choice classification

- **WHEN** ordinary choice selects a renamed shell provider tool or a hosted web-search alias
- **THEN** shell SHALL use the function shape with canonical shell name; search SHALL use only canonical hosted type

### Requirement: OpenAI ordinary choice classification boundary

Ordinary forced-choice classification SHALL NOT remove supported declarations/bidirectional mappings, alter separate allowedTools resolution or introduce name validation.

#### Scenario: OpenAI ordinary choice classification boundary

- **WHEN** ordinary forced shell choice is used instead of allowedTools
- **THEN** the shell declaration and mappings SHALL remain supported; a later allowedTools selection SHALL still use the declaration-aware shell shape

### Requirement: OpenAI automatic web-source include policy

With a web-search tool, automatic web_search_call.action.sources SHALL default on for ordinary OpenAI models, but SHALL be suppressed by model capability false or includeWebSearchSources:false. Per-call true SHALL NOT override disabled capability. No web-search tool SHALL mean no automatic source include.

#### Scenario: OpenAI automatic web-source include policy

- **WHEN** a web tool is supplied with per-call true on a source-include-disabled model
- **THEN** the tool SHALL remain while automatic web sources SHALL be omitted

### Requirement: OpenAI include ownership and independence

Caller include values SHALL remain even when automatic web sources are disabled. Unrelated automatic includes SHALL remain independent.

#### Scenario: OpenAI include ownership and independence

- **WHEN** caller explicitly includes web_search_call.action.sources with automatic sources disabled alongside code-interpreter, logprobs or encrypted-reasoning includes
- **THEN** explicit web sources SHALL survive and unrelated includes SHALL retain their own rules

### Requirement: OpenAI allowed-tools declaration resolution

With nonempty declarations and present allowedTools, each name SHALL resolve against emitted declarations, direct name before canonical alias, retaining source order/duplicates. Function/custom/MCP/supported hosted selections SHALL use their Responses allowed_tools shapes. Direct-name/alias collisions SHALL warn unsupported and select the direct name.

#### Scenario: OpenAI allowed-tools declaration resolution

- **WHEN** a function named web_search collides with a web-search canonical alias and is selected twice
- **THEN** both positions SHALL select the direct function and a shadowing warning SHALL be emitted

### Requirement: OpenAI unselectable and unknown allowed-tools names

Ambiguous aliases or unallowlistable known selections (namespace-contained/deferred functions and unsupported hosted kinds including tool_search) SHALL warn and drop. Unknown names SHALL warn but be sent as mapped functions. Preparation SHALL fail before transport only if no entries remain (including empty selection), identifying dropped names in source order.

#### Scenario: OpenAI unselectable and unknown allowed-tools names

- **WHEN** allowedTools mixes ambiguous mcp, deferred function, tool_search and an unknown name
- **THEN** the first three SHALL warn/drop in source order; the unknown SHALL warn and survive as a mapped function, avoiding empty-selection failure

### Requirement: OpenAI allowed-tools presence defaults and ownership

Without declarations, tools/choice SHALL be omitted even if allowedTools/toolChoice is supplied. Non-nil allowedTools SHALL override ordinary choice even with empty toolNames. Mode SHALL default auto; supported domain SHALL be auto|required without extra runtime mode check in preparation. Resolution SHALL NOT mutate caller tools, option slices or mappings.

#### Scenario: OpenAI allowed-tools presence defaults and ownership

- **WHEN** declarations exist but non-nil allowedTools has empty toolNames and an ordinary choice
- **THEN** allowedTools SHALL override and preparation SHALL fail locally for no allowed entries, leaving all caller-owned inputs unchanged

### Requirement: OpenAI generated built-in output taxonomy

Generated provider-executed built-ins SHALL include web_search_call, file_search_call, code_interpreter_call, image_generation_call, local_shell_call, shell_call+shell_call_output, apply_patch_call, tool_search_call+tool_search_output, computer_call, mcp_call, mcp_approval_request and compaction.

#### Scenario: OpenAI generated built-in output taxonomy

- **WHEN** the response contains a web_search_call with ID search_1
- **THEN** conversion SHALL emit the corresponding provider-executed tool call and tool result linked to search_1 rather than an ordinary client function call

#### Scenario: Report web-search outcome in unary and streaming results

- **WHEN** a unary `web_search_call` item or its streaming `output_item.done` event has a status other than `completed`
- **THEN** the tool result SHALL set `IsError` and contain only the original status as `{"status": "<status>"}`, even when the item has an action
- **AND** a `completed` item SHALL retain the success result shape, or an empty object if there is no action
- **AND** both paths SHALL preserve the call ID, configured tool name, and existing standalone source and citation mapping

### Requirement: OpenAI annotation source title field

Annotation-derived sources SHALL use canonical Title for URL citation title and document filename (or file ID without filename). Legacy Text SHALL NOT carry source titles.

#### Scenario: OpenAI annotation source title field

- **WHEN** message annotations include a URL citation and a document without a filename
- **THEN** sources SHALL place URL title and document file ID in Title, leaving Text empty

### Requirement: OpenAI generated logprobs metadata normalization

Requested non-null output-text logprobs arrays, even [], SHALL each add an outer entry to ProviderMetadata["openai"].logprobs in response order. Tokens SHALL preserve order and token/logprob/top_logprobs alternatives (token/logprob), without provider byte arrays. Null/missing SHALL add no entry; unrequested logprobs SHALL add no field.

#### Scenario: OpenAI generated logprobs metadata normalization

- **WHEN** requested logprobs contain token alternatives in one content part, [] in another and null in a third
- **THEN** metadata SHALL retain ordered normalized token and empty arrays, omit null and byte arrays, and be absent if unrequested

### Requirement: OpenAI streaming logprobs normalization

Requested non-null response.output_text.delta.logprobs arrays, including [], SHALL accumulate in event order on final PartFinish at ProviderMetadata["openai"].logprobs with unary-normalized token/top-alternative shape. Null/missing SHALL add no outer entry; unrequested stream logprobs SHALL add no field.

#### Scenario: OpenAI streaming logprobs normalization

- **WHEN** requested stream deltas have token alternatives, an empty array and a null logprobs value
- **THEN** final finish SHALL retain token and empty arrays in delta order, without byte fields or null entries

### Requirement: OpenAI property-name normalization warning contract

Each affected schema SHALL emit exactly one compatibility warning with feature `JSON Schema propertyNames` and details `OpenAI does not support JSON Schema propertyNames. It was removed before sending the schema, so OpenAI will not enforce property-name constraints.`

#### Scenario: OpenAI property-name normalization warning contract

- **WHEN** one schema has multiple nested string-schema propertyNames keywords
- **THEN** all SHALL be removed but only one warning SHALL be emitted with the exact feature and details

### Requirement: OpenAI stream response envelope lifecycle

`response.created` SHALL emit stream start and response metadata. `response.completed`, `response.incomplete` and `response.failed` SHALL supply mapped finish reason and usage. After a handed-off stream emits an error part, EOF alone SHALL NOT change its finish to `interrupted`. A clean EOF without a terminal response or stream error SHALL emit one finish with unified reason `interrupted` and no raw reason.

#### Scenario: OpenAI stream response envelope lifecycle

- **WHEN** a stream emits response.created, content events and then response.incomplete with usage
- **THEN** start and response metadata SHALL precede content, followed by finish with that usage and finish reason

#### Scenario: Clean EOF with partial output

- **WHEN** a Responses stream, including Mantle Responses, ends cleanly before a terminal response or error
- **THEN** the final finish SHALL be `interrupted`, with no raw reason and with finish metadata accumulated so far
- **AND** prior text, reasoning, tool input and complete tool calls SHALL remain visible without any synthetic block ends or unfinished tool calls

#### Scenario: Stream error then close

- **WHEN** a handed-off stream emits an `error` event and ends without a terminal response
- **THEN** it SHALL emit an error part and one final finish with unified reason `error`

#### Scenario: Adapter cannot convert a decoded output item

- **WHEN** a handed-off stream emits an error part for a local output-item conversion failure
- **THEN** a later provider terminal event SHALL retain its normal mapping, including any provider error details
- **AND** a close without a terminal event or other stream error SHALL NOT emit a finish

#### Scenario: Cancellation before close

- **WHEN** the call is canceled before stream finalization
- **THEN** EOF SHALL NOT synthesize an interrupted finish

### Requirement: OpenAI stream content event mapping

Message `output_item.added`/`output_text.delta`/`output_item.done` SHALL emit text start/delta/end with phase/annotations. `function_call_arguments.delta`/`output_item.done` SHALL emit tool-input start/delta/end then tool-call. Reasoning summary events SHALL emit reasoning start/delta/end. Provider-executed tools SHALL emit their lifecycle parts with ProviderExecuted.

#### Scenario: OpenAI stream content event mapping

- **WHEN** message added, output_text.delta and message done events arrive with phase and annotations
- **THEN** text-start, text-delta and text-end SHALL appear in order carrying phase and annotations

### Requirement: Assistant function arguments from history

String-valued `function_call` input SHALL become unchanged `arguments` text if accepted as JSON by the registered upstream parser, or remain JSON-encoded otherwise. Inputs provided as objects SHALL retain their existing encoding.

#### Scenario: Assistant function call with serialized arguments
- **WHEN** the input of an assistant call emitted as `function_call` is a string containing JSON text accepted by the registered upstream parser
- **THEN** the request SHALL use that text unchanged as `arguments`, including whitespace and non-object JSON values

#### Scenario: Assistant function call with malformed argument text
- **WHEN** the input of an assistant call emitted as `function_call` is a string containing malformed or rejected JSON text
- **THEN** the request SHALL keep the JSON encoding of the original string as `arguments`

### Requirement: Tool-call input serialization matches upstream

Tool-call input strings that the OpenAI Responses adapter builds from structured data SHALL be compact JSON without HTML escaping of `<`, `>` and `&`, with fields in the order upstream serializes them.

#### Scenario: Code containing comparison operators
- **WHEN** a code interpreter call's code contains `<` or `>`
- **THEN** the tool-call input string SHALL contain those characters unescaped

#### Scenario: Apply-patch input field order
- **WHEN** an apply-patch call completes
- **THEN** its input SHALL be `{"callId":...,"operation":{"type":...,"path":...,"diff":...}}`, with no `diff` for a delete operation

#### Scenario: Local shell action field order
- **WHEN** a local shell call completes
- **THEN** its action SHALL serialize `type`, `command`, then any of `env`, `timeoutMs`, `user` and `workingDirectory`

### Requirement: Streamed code interpreter and apply-patch arguments

The adapter SHALL JSON-escape string fragments when building input deltas for
code interpreter and apply-patch, including container IDs, patch call IDs and
paths. For a consistent provider event sequence, the concatenated deltas SHALL
decode to the same arguments as the final tool call. Nonempty code or diff
fragments SHALL stream before the end of input.

#### Scenario: Completion supplies the whole code or diff

- **WHEN** an input starts but no nonempty code or diff delta arrives before the completion event supplies the field
- **THEN** the adapter emits the escaped completed field before closing the input and publishing the call

#### Scenario: Provider completion disagrees with earlier deltas

- **WHEN** the provider supplies completed arguments that contradict already published fragments
- **THEN** the completed provider value remains authoritative for the tool call
- **AND** append-only input deltas are not replayed, repaired or treated as final arguments

#### Scenario: Code interpreter completes before its output item

- **WHEN** the code interpreter's code-completion event arrives before item completion
- **THEN** the call uses that code and the container ID from item start, and the later item completion publishes the result without revising the call
- **AND** if code completion is absent, item completion supplies the final code and, when present, the final container ID

### Requirement: Streaming finish reports the created response ID

The streaming finish part SHALL report the response ID from `response.created` as `responseId` provider metadata, even when a later event carries a different ID.

#### Scenario: Rotated response IDs
- **WHEN** `response.created` carries ID `resp_a` and `response.completed` carries ID `resp_b`
- **THEN** the finish part's `responseId` SHALL be `resp_a`

### Requirement: Stored reasoning-model text references require preceding reasoning

Stored assistant text on reasoning models SHALL use an item reference only when reasoning precedes it in the same assistant message. Otherwise the text SHALL be reconstructed inline. Repeated eligible text item IDs within one assistant message SHALL produce one reference. Conversation skipping and non-reasoning stored-text behavior SHALL remain unchanged.

#### Scenario: Reasoning was removed from stored history
- **WHEN** stored reasoning-model text retains an item ID but no preceding reasoning part
- **THEN** unary and streaming request conversion SHALL send inline assistant text instead of an invalid stored reference
- **AND** shared Mantle conversion SHALL retain the same safeguard

#### Scenario: Repeated references share a reasoning item
- **WHEN** multiple text parts carry the same stored item ID after a reasoning part
- **THEN** one item reference SHALL be sent for that text ID

### Requirement: Shell execution controls round-trip

Shell tool calls SHALL expose `action.timeout_ms` and `action.max_output_length` as `timeoutMs` and `maxOutputLength` in the tool input, omitting null or absent values, in both unary and streaming responses. Provider-executed `shell_call_output` results SHALL include `maxOutputLength` when present. Shell tool results carrying `maxOutputLength` SHALL be sent as `shell_call_output.max_output_length` in stored and stateless history.

#### Scenario: Model-requested execution controls
- **WHEN** a `shell_call` carries `timeout_ms: 1000` and `max_output_length: 2048`
- **THEN** the tool input SHALL be `{"action":{"commands":[...],"timeoutMs":1000,"maxOutputLength":2048}}`

#### Scenario: Null execution controls
- **WHEN** both controls are null or absent
- **THEN** the tool input SHALL contain only `commands`

#### Scenario: Output length round trip
- **WHEN** a shell tool result contains `maxOutputLength: 10000`
- **THEN** the next request's `shell_call_output` SHALL contain `max_output_length: 10000`, and SHALL omit it when the result has none

### Requirement: Responses input transformation metadata

The adapter SHALL project `input_transformations` to `inputTransformations` in the existing provider metadata namespace of unary results and in finish parts for `response.completed`, `response.incomplete`, and `response.failed`. Entries SHALL retain their order, optional nullable `id`, and string-valued `type`, `action`, and `reason`, including unrecognized strings. Other response metadata and finish behavior SHALL remain unchanged.

#### Scenario: Terminal response reports transformed items

- **WHEN** a unary or terminal stream response reports input transformations
- **THEN** the result or finish part includes those entries under the active provider metadata namespace
- **AND** an omitted entry ID stays omitted, and an explicit null ID stays null

#### Scenario: Empty and unreported transformations are distinct

- **WHEN** a unary or terminal stream response contains an empty transformations array
- **THEN** the metadata contains `inputTransformations: []`
- **AND** the metadata omits the key for missing or null arrays

### Requirement: Native GPT-6.2 model catalog

The native Responses advisory `ModelIDs()` list SHALL include `gpt-6.2-astra` and `gpt-6.2-sol`. Both exact IDs SHALL support reasoning efforts `low`, `medium`, `high`, `xhigh`, and `max`, developer system messages, configuration updates, async tools and priority processing. They SHALL NOT support flex processing or non-reasoning sampling parameters.

#### Scenario: Native GPT-6.2 reasoning and service tiers
- **WHEN** either exact native GPT-6.2 model receives portable reasoning `none`
- **THEN** it sends reasoning effort `low` with a compatibility warning
- **AND** a requested `flex` service tier is omitted with an unsupported `serviceTier` warning
- **AND** a requested `priority` service tier is retained without a service-tier warning

#### Scenario: Mantle remains separately verified
- **WHEN** a model ID has the `openai.` Mantle prefix
- **THEN** the native GPT-6.2 catalog entries do not enable new endpoint capabilities or add Mantle advisory IDs

### Requirement: Bounded Responses stream startup and native error eligibility

OpenAI Responses SHALL treat `response.created` as provisional and wait up to 50 ms per startup read after `response.in_progress`, subject to existing buffer limits and cancellation. The adapter SHALL return a classified failure found before handoff as a setup error and emit subsequent failures in the selected stream.

#### Scenario: Equivalent early and delayed failures
- **WHEN** a classified transient error follows `response.in_progress`
- **THEN** an error received within the startup grace SHALL be returned as a setup error, and the same error received after handoff SHALL be emitted as an error part with the same native classification

#### Scenario: Paused accepted stream
- **WHEN** the provider sends `response.in_progress` and pauses without another startup event
- **THEN** the stream SHALL become available without waiting for the first content event, and subsequent parts SHALL be delivered in order

#### Scenario: Exact streamed quota exhaustion
- **WHEN** a classified SSE error has a nonempty message and either an ordinary error envelope has the exact code or error type `insufficient_quota` or a `response.failed` envelope has that exact nested error code
- **THEN** the native error SHALL be non-retryable in both setup and streaming paths without substituting its status, message or structured evidence
- **AND** an ordinary rate limit or prose mentioning quota SHALL NOT by itself trigger the quota override

#### Scenario: Provider-side work before selection
- **WHEN** an eligible error is returned from setup
- **THEN** eligibility SHALL NOT imply the provider did no work or guarantee exactly-once execution

### Requirement: Validate OpenAI web-search tool arguments before a request

The provider SHALL validate known optional arguments for `openai.web_search` and `openai.web_search_preview` before HTTP. Known present null, incorrect types, or invalid enum values SHALL cause request preparation to fail in both generate and stream. Omitted fields SHALL stay omitted. Unknown top-level and nested fields SHALL be stripped without warnings.

#### Scenario: Empty search filters and explicit false

- **WHEN** a declaration supplies an empty `filters` object, an empty domain list, or `externalWebAccess: false` for `openai.web_search`
- **THEN** the corresponding empty object, empty array, or false SHALL appear in the native declaration

#### Scenario: Preview ignores search-only options

- **WHEN** a declaration supplies `filters` or `externalWebAccess` for `openai.web_search_preview`
- **THEN** those keys SHALL be ignored without validation or warnings

#### Scenario: Invalid known web-search arguments

- **WHEN** a declaration supplies null or a wrong type for a known argument, including a domain list, its elements, or a user location member, or supplies an unrecognized search context size or location type
- **THEN** request preparation SHALL fail without invoking the transport

### Requirement: Responses advisory catalog IDs

ModelIDs SHALL return a sorted defensive copy of IDs advertised for Responses by the registered upstream language catalog. Constructors SHALL continue accepting arbitrary IDs.

#### Scenario: Chat-only preview IDs are not advertised
- **WHEN** ModelIDs is called
- **THEN** it SHALL omit the six gpt-4o audio/search preview IDs that upstream advertises only for Chat

### Requirement: Independent Responses service tiers

The provider SHALL gate service tiers using the resolved row's explicit flex and priority capabilities, preserving canonical warnings for unsupported tiers.

#### Scenario: Nano priority is supported
- **WHEN** gpt-5-nano or gpt-5.4-nano requests priority processing
- **THEN** the serialized request SHALL retain service_tier priority without warning
