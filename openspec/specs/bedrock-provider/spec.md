## Purpose

Define the AWS Bedrock provider module, its `provider.LanguageModel` implementation driving the Bedrock Converse API, request/response conversion, authentication, streaming, error semantics, and registry integration.

## Requirements

### Requirement: Module location and naming

The Bedrock provider SHALL be implemented as a separate Go module located at `providers/bedrock/` with module path `github.com/grafana/ai-sdk/providers/bedrock`. It MUST NOT be a subpackage of the root `aisdk` module and MUST NOT depend on `providers/anthropic`.

#### Scenario: Module path

- **WHEN** a consumer runs `go get github.com/grafana/ai-sdk/providers/bedrock`
- **THEN** the module is fetched independently of the root `github.com/grafana/ai-sdk` module

#### Scenario: Dependency isolation

- **WHEN** a consumer imports only the root `aisdk` package
- **THEN** `github.com/aws/aws-sdk-go-v2` MUST NOT appear in their dependency graph

#### Scenario: Independent from anthropic module

- **WHEN** the `providers/bedrock` module is inspected
- **THEN** it MUST NOT import `github.com/grafana/ai-sdk/providers/anthropic` or any of its packages

### Requirement: LanguageModel interface implementation

The Bedrock provider SHALL implement `provider.LanguageModel` from `github.com/grafana/ai-sdk/provider`. The implementation MUST drive the AWS Bedrock Converse API (`/model/{modelID}/converse` for non-streaming, `/model/{modelID}/converse-stream` for streaming).

#### Scenario: Conformance with LanguageModel

- **WHEN** the provider returns a model from `New(modelID, opts...)`
- **THEN** the returned value implements `SpecificationVersion`, `Provider`, `ModelID`, `SupportedURLs`, `DoStream`, and `DoGenerate`

#### Scenario: SpecificationVersion is v4

- **WHEN** a consumer calls `SpecificationVersion()` on a Bedrock model
- **THEN** the returned value is `"v4"`

#### Scenario: Provider name

- **WHEN** a consumer calls `Provider()` on a Bedrock model
- **THEN** the returned value is `"amazon-bedrock"`, matching the upstream provider key

### Requirement: Constructor and options

The provider SHALL expose a single constructor `New(modelID string, opts ...Option) provider.LanguageModel` that accepts functional options for region, credentials, base URL, SigV4 signing service, HTTP client, request headers, and ID generation.

#### Scenario: Basic construction

- **WHEN** a consumer calls `bedrock.New("anthropic.claude-sonnet-4-5-20250929-v1:0", bedrock.WithRegion("us-east-1"))`
- **THEN** the call returns a `provider.LanguageModel` whose `ModelID()` equals the supplied model ID

#### Scenario: Bearer token takes precedence over SigV4

- **WHEN** a consumer constructs the provider with both `WithBearerToken("token")` and credentials configured
- **THEN** outgoing requests carry `Authorization: Bearer token` and no SigV4 signature headers

#### Scenario: Custom HTTP client

- **WHEN** a consumer supplies `WithHTTPClient(client)` and makes a call
- **THEN** the request is dispatched through the supplied client

#### Scenario: Custom base URL

- **WHEN** a consumer supplies `WithBaseURL("https://custom.example.com")`
- **THEN** the provider issues requests against `https://custom.example.com/model/{modelID}/converse[-stream]` instead of the default AWS endpoint

#### Scenario: Custom signing service

- **WHEN** a consumer supplies `WithSigningService("bedrock-mantle")`
- **THEN** SigV4 signatures use `bedrock-mantle` as the credential-scope service name regardless of the endpoint host

#### Scenario: Application inference-profile ARN

- **WHEN** the model ID is an application inference-profile ARN
- **THEN** the Converse and ConverseStream request paths preserve the ARN `:` and `/` delimiters while ordinary model IDs remain URL-segment escaped

### Requirement: AWS authentication

Without a bearer token, or when explicitly configured for SigV4 only, the provider SHALL SigV4-sign outbound POST requests with bodies using configured `aws.CredentialsProvider` credentials or the AWS SDK v2 default chain. Bodyless or non-POST requests MUST be unsigned. Per request, `WithSigningService` SHALL override host inference: `bedrock-mantle.<region>.api.aws` selects `bedrock-mantle`; other hosts select `bedrock`. Service resolution MUST NOT affect bearer authentication.

#### Scenario: Default credential chain

- **WHEN** the consumer constructs the provider without `WithCredentials` or `WithBearerToken` and no bearer token is selected
- **THEN** the provider uses AWS SDK v2's default credential resolution (env vars, shared config, EC2/IRSA, etc.) at request time

#### Scenario: Explicit credentials provider

- **WHEN** the consumer passes `WithCredentials(cp)` where `cp` is an `aws.CredentialsProvider` and SigV4 is selected
- **THEN** the provider signs requests using credentials returned by `cp.Retrieve(ctx)` for the configured region

#### Scenario: Bearer token via environment

- **WHEN** the env var `AWS_BEARER_TOKEN_BEDROCK` is set and neither `WithBearerToken` nor SigV4-only mode is used
- **THEN** the provider sends `Authorization: Bearer <env value>` and skips SigV4

#### Scenario: Explicit SigV4 is not displaced by bearer credentials

- **WHEN** a consumer opts into SigV4-only mode and bearer credentials are present, whether ambient or explicitly supplied
- **THEN** the provider uses SigV4 independent of bearer settings or constructor option order
- **AND** if the signing credentials are unavailable, it fails without trying bearer authentication

#### Scenario: SigV4 service and region

- **WHEN** the provider signs a request for the default Bedrock Runtime endpoint in region `us-east-1` without a signing-service override
- **THEN** the signature uses service name `bedrock` and the configured region

#### Scenario: Mantle endpoint infers bedrock-mantle service

- **WHEN** `WithBaseURL` targets a Bedrock Mantle host (`bedrock-mantle.<region>.api.aws`) and no signing-service override is configured
- **THEN** the signature uses service name `bedrock-mantle` and the configured region

#### Scenario: Explicit signing service overrides host inference

- **WHEN** a signing-service override is configured via `WithSigningService`
- **THEN** the signature uses the overriding service name even when the endpoint host would otherwise infer a different service (for example, a Mantle host forced to `bedrock`, or a non-Mantle proxy host forced to `bedrock-mantle`)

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

### Requirement: Selective Converse guard-content per-part options

The Bedrock adapter SHALL accept typed user text and inline image `guardContent` controls under `amazonBedrock` or legacy `bedrock` in both DoGenerate and DoStream. Enabled text SHALL use `{guardContent:{text:{text:<part text>,qualifiers:<optional array>}}}`; enabled images SHALL use `{guardContent:{image:{format,source}}}`. Only enabled parts SHALL change; absent/false controls SHALL preserve ordinary conversion.

#### Scenario: Mixed protected and unprotected user text

- **WHEN** a user message has `guardContent:true` text with two valid qualifiers, followed by ordinary text and `guardContent:false` text, followed by guarded text with an explicitly empty qualifier array
- **THEN** the Converse request contains corresponding guarded, ordinary, ordinary and guarded text blocks in that order, with both qualifier arrays (including `[]`) retained and with no qualifiers on ordinary blocks

#### Scenario: Guarded inline image among ordinary image and text

- **WHEN** a user message contains an inline image with `guardContent:true`, an inline image with `guardContent:false` and an ordinary text part
- **THEN** the first image alone is wrapped under `guardContent.image` with identical format/base64 bytes, while the other image and text remain ordinary blocks in original order

#### Scenario: Legacy part options

- **WHEN** a user text or inline image part has `guardContent:true` under legacy `bedrock` only, or modern `amazonBedrock:null` with legacy `bedrock.guardContent:true`
- **THEN** that part is guarded

#### Scenario: Modern part options take precedence

- **WHEN** modern non-null `amazonBedrock.guardContent:false` and legacy `bedrock.guardContent:true` coexist on a user text or inline image part
- **THEN** the ordinary block is emitted without merging legacy controls
- **AND** a modern object containing only unrelated keys likewise suppresses legacy fallback

#### Scenario: Unrelated typed Bedrock options on target parts

- **WHEN** a user text or inline image part carries typed `FilePartOptions` with citations in its Bedrock namespace, or an inline image carries typed text-part qualifier options without an enabled image guard flag
- **THEN** conversion ignores controls unrelated to that part and emits its ordinary text or image block without a typed-option mismatch error
- **AND** recognized guard controls, if also present for that part, retain strict validation and modern/legacy precedence

#### Scenario: Typed guard controls on a non-target document

- **WHEN** a user document part carries typed image- or text-part guard options in its Bedrock namespace
- **THEN** it remains an ordinary document, with no `guardContent` and no typed-option mismatch error
- **AND** typed `FilePartOptions.Citations` on a document continue to enable citations

#### Scenario: Validate text controls even when guard flag is false

- **WHEN** a text part's recognized raw or typed guard control is not boolean, is explicitly null, or has non-array, non-string, null or unknown qualifier values (including when `guardContent:false`)
- **THEN** request conversion returns an error before either endpoint issues an HTTP request rather than silently emitting ordinary or guarded content

#### Scenario: Validate image controls without applying text qualifiers

- **WHEN** an inline image's recognized raw or typed guard control is not boolean or is explicitly null
- **THEN** request conversion returns an error before an HTTP request
- **AND** text-only qualifier properties do not turn image, document, video, S3 URL image, or tool-result image content into guarded content

#### Scenario: Existing non-user content and default shape

- **WHEN** selective controls are absent or false, or the prompt contains system, assistant, tool-result, document, video or S3 URL image parts
- **THEN** the existing request content/ordering and top-level `guardrailConfig` passthrough remain unchanged and no `guardContent` member is emitted for those parts, including when an image/text guard option is attached to a non-target part

#### Scenario: Both Converse endpoints

- **WHEN** the same guarded user prompt is sent via DoGenerate and DoStream
- **THEN** `/converse` and `/converse-stream` each receive the equivalent `messages[*].content[*].guardContent` shape before decoding the response

### Requirement: Unary guarded-input intervention fidelity

When a non-streaming Converse response reports `stopReason: guardrail_intervened` and a trace and usage, the provider SHALL expose the content-filter finish reason while preserving the provider trace and reported usage. An authentic upstream response fixture SHALL be used for parity verification; a recorded stream guardrail event SHALL NOT be treated as proof of selective guarded input.

#### Scenario: Registered upstream intervention response

- **WHEN** the exact registered `amazon-bedrock-guard-content-intervened.json` unary fixture is replayed for a guarded query text request with trace-enabled top-level guardrailConfig
- **THEN** the result has raw finish reason `guardrail_intervened`, unified `content-filter`, the reported response text, `providerMetadata.bedrock.trace.guardrail.inputAssessment` including the blocked topic policy, and the fixture's input/output/cache/total and raw usage values
- **AND** the provider request snapshot contains guarded query text and unchanged top-level guardrailConfig

### Requirement: Top-level Converse provider option pass-through

The provider SHALL pass unmatched `amazonBedrock` properties to the Converse request top level without changing their names or interpreting their values. Absent/null `amazonBedrock` SHALL fall back to legacy `bedrock`; non-null modern options SHALL take complete precedence without merging. `reasoningConfig`, `additionalModelRequestFields`, `serviceTier`, `structuredOutputMode`, and `requestMetadata` SHALL be excluded from direct pass-through so specialized conversion remains authoritative.

#### Scenario: Guardrail configuration pass-through

- **WHEN** raw `amazonBedrock` provider options include `guardrailConfig` with identifier, version, trace, and stream processing mode fields
- **THEN** the request body includes the unchanged `guardrailConfig` object at the top level

#### Scenario: Forwarded known options

- **WHEN** a caller supplies supported call-level `anthropicBeta` or `cachePoint` options
- **THEN** the request includes their typed values under their canonical top-level names

#### Scenario: Legacy namespace pass-through

- **WHEN** `amazonBedrock` is absent and raw `bedrock` provider options include an additional top-level Converse property
- **THEN** the request body includes that property unchanged

#### Scenario: Modern namespace precedence

- **WHEN** both namespaces contain additional top-level Converse properties and `amazonBedrock` is non-null
- **THEN** only properties from `amazonBedrock` are used and legacy properties are not merged

#### Scenario: Null modern namespace falls back to legacy

- **WHEN** `amazonBedrock` is null and `bedrock` contains provider options
- **THEN** the request uses the legacy provider options

#### Scenario: Active tool configuration remains authoritative

- **WHEN** pass-through options contain `toolConfig` and the call has active tools
- **THEN** the generated `toolConfig` for the active tools overrides the pass-through value

### Requirement: Anthropic-specific pass-through via additionalModelRequestFields

When the model is Anthropic on Bedrock (an ID containing `anthropic`, an explicit Anthropic constructor family, or an application inference-profile ARN with explicitly configured `reasoningConfig.budgetTokens`), the provider SHALL route Anthropic-specific options through `additionalModelRequestFields`. For non-Anthropic models, Anthropic-only options MUST be ignored and a warning emitted.

#### Scenario: Thinking enabled with budget tokens

- **WHEN** the model ID is `anthropic.claude-sonnet-4-5-20250929-v1:0` and provider options include `reasoningConfig.type = "enabled"` with `budgetTokens = 2048`
- **THEN** the request body's `additionalModelRequestFields.thinking` is `{type: "enabled", budget_tokens: 2048}` and `inferenceConfig.maxTokens` is increased by the budget

#### Scenario: Application inference profile budget enables Anthropic thinking

- **WHEN** an application inference-profile ARN is called with explicitly configured `reasoningConfig.type = enabled` and `budgetTokens = 1024` but no explicit family
- **THEN** the request contains `thinking: {type: "enabled", budget_tokens: 1024}` and does not warn that `budgetTokens` is unsupported

#### Scenario: Anthropic effort level

- **WHEN** the model ID is Anthropic on Bedrock and provider options set `maxReasoningEffort = "high"`
- **THEN** the request body's `additionalModelRequestFields.output_config.effort` is `"high"`

#### Scenario: Anthropic betas

- **WHEN** Anthropic provider tools require beta flags and the caller supplies `anthropicBeta`
- **THEN** the request body's `additionalModelRequestFields.anthropic_beta` contains caller betas followed by tool-required betas, overriding any conflicting raw pass-through `anthropic_beta`

#### Scenario: Anthropic-only options on non-Anthropic model

- **WHEN** the model ID is `mistral.mistral-large-2407-v1:0` and provider options include `budgetTokens`
- **THEN** the request emits a `Warning{Type: "unsupported", Feature: "budgetTokens", Details: "applies only to Anthropic models on Bedrock"}` and omits `thinking` from the request

#### Scenario: Anthropic thinking disables temperature/topP/topK

- **WHEN** thinking is enabled and the consumer sets `Temperature`, `TopP`, or `TopK`
- **THEN** each is dropped from `inferenceConfig` and a `Warning{Type: "unsupported", Feature: "<param>", Details: "not supported when thinking is enabled"}` is emitted

### Requirement: Root reasoning resolution for Anthropic models

For custom `provider.CallOptions.Reasoning` other than `none`, Anthropic Bedrock models SHALL select thinking from registered upstream capabilities, including explicit constructor family and profile ARNs with explicit reasoning budget. Adaptive models SHALL use effort; budget models SHALL derive a budget from maximum output tokens and add it to `inferenceConfig.maxTokens`.

#### Scenario: Adaptive-capable model receives adaptive thinking and effort

- **WHEN** root reasoning is `high` for `anthropic.claude-sonnet-4-6-v1:0`
- **THEN** `additionalModelRequestFields.thinking` SHALL equal `{type: "adaptive"}`
- **AND** `additionalModelRequestFields.output_config.effort` SHALL equal `high`
- **AND** the request SHALL NOT include a reasoning budget or budget-derived `inferenceConfig.maxTokens`

#### Scenario: Dated and regional IDs retain capability-derived budgets

- **WHEN** root reasoning is `high` for `us.anthropic.claude-sonnet-4-5-20250929-v1:0` or `anthropic.claude-opus-4-1-20250805-v1:0`
- **THEN** budget-token thinking uses the registered capability maxima of 64000 or 32000 respectively and the corresponding 38400 or 19200 high budget; explicit nonzero budget overrides the derived budget

#### Scenario: Raw zero budget retains explicit presence

- **WHEN** an application inference-profile ARN has raw `reasoningConfig = {type: "enabled", budgetTokens: 0}`
- **THEN** the provider identifies the Anthropic family and emits `thinking = {type: "enabled", budget_tokens: 0}` with default `inferenceConfig.maxTokens = 4096`
- **AND** a raw zero budget overrides a derived root-reasoning budget on an Anthropic model

#### Scenario: Older Opus models use their capability maximum

- **WHEN** root reasoning is `high` for Claude Opus 4.1 or another older Claude Opus 4.x model with a `32000` capability maximum
- **THEN** the reasoning budget SHALL equal `19200`, derived from that maximum

#### Scenario: Older model retains budget-token thinking

- **WHEN** root reasoning is `high` for `anthropic.claude-sonnet-4-5-20250929-v1:0`
- **THEN** `additionalModelRequestFields.thinking.type` SHALL equal `enabled`
- **AND** `additionalModelRequestFields.thinking.budget_tokens` SHALL equal `38400`
- **AND** `inferenceConfig.maxTokens` SHALL equal `42496`
- **AND** `additionalModelRequestFields.output_config.effort` SHALL be omitted

#### Scenario: Unknown Claude ID uses adaptive fallback

- **WHEN** root reasoning is `high` for an unrecognized Anthropic model ID containing `claude-` but not matching a known or legacy Claude family
- **THEN** the pinned capability fallback has a 128000-token maximum and the request uses adaptive thinking with `output_config.effort = high`, not a derived token budget

#### Scenario: Unknown non-Claude Anthropic profile uses conservative fallback

- **WHEN** root reasoning is `high` for an opaque non-Claude application inference-profile ARN with explicit Anthropic constructor family and no explicit budget
- **THEN** the pinned capability fallback has a 4096-token maximum and the request uses enabled budget-token thinking with a high-level budget derived from that maximum, not adaptive thinking

#### Scenario: Known legacy Claude retains conservative budget fallback

- **WHEN** root reasoning is `high` for a legacy Claude 3 model ID that does not match a newer Claude capability family
- **THEN** the pinned capability maximum is 4096 and the request uses enabled budget-token thinking rather than the unknown-Claude adaptive fallback

#### Scenario: Older Sonnet models use their capability maximum

- **WHEN** root reasoning is `high` for a non-adaptive Claude Sonnet 4.x model such as `anthropic.claude-sonnet-4-20250514-v1:0` (not Sonnet 4.6)
- **THEN** the reasoning budget SHALL equal `38400`, derived from a `64000` maximum

#### Scenario: Opus 4 and 4.1 use their capability maximum

- **WHEN** root reasoning is `high` for Claude Opus 4 or 4.1, such as `anthropic.claude-opus-4-20250514-v1:0` or `anthropic.claude-opus-4-1-20250805-v1:0`
- **THEN** the reasoning budget SHALL equal `19200`, derived from a `32000` maximum

#### Scenario: Opus 4.5 uses its larger capability maximum

- **WHEN** root reasoning is `high` for `anthropic.claude-opus-4-5-20251101-v1:0`
- **THEN** the reasoning budget SHALL equal `38400`, derived from a `64000` maximum, without adaptive thinking

#### Scenario: Adaptive effort compatibility mapping

- **WHEN** root reasoning is `minimal` for an adaptive-capable Anthropic Bedrock model
- **THEN** `additionalModelRequestFields.output_config.effort` SHALL equal `low`
- **AND** the provider SHALL emit a compatibility warning for `reasoning`

#### Scenario: Provider-default reasoning is omitted

- **WHEN** root reasoning is unset or `provider-default`
- **THEN** the provider SHALL NOT derive thinking or effort configuration from root reasoning

#### Scenario: Reasoning none disables Anthropic thinking

- **WHEN** root reasoning is `none` for an Anthropic Bedrock model that accepts disabled thinking, such as Claude Sonnet 4.5
- **THEN** the request SHALL send `additionalModelRequestFields.thinking = {type: "disabled"}` without a derived reasoning budget or effort

#### Scenario: Partial provider config preserves adaptive derivation

- **WHEN** root reasoning is `high` for an adaptive-capable Anthropic model and provider `reasoningConfig.display` is `summarized`
- **THEN** the request SHALL use adaptive thinking with display `summarized`
- **AND** `additionalModelRequestFields.output_config.effort` SHALL equal `high`

#### Scenario: Explicit enabled config retains derived effort

- **WHEN** root reasoning is `high` for an adaptive-capable Anthropic model and provider reasoning config sets type `enabled` with a token budget
- **THEN** the request SHALL use the explicit enabled type and token budget
- **AND** `additionalModelRequestFields.output_config.effort` SHALL equal `high`

#### Scenario: Disabled provider config clears derived values

- **WHEN** custom root reasoning is combined with provider reasoning config type `disabled`
- **THEN** the request SHALL omit derived reasoning budget and effort

#### Scenario: Reasoning none overrides partial provider config

- **WHEN** root reasoning is `none` for Claude Sonnet 4.5 and provider reasoning config only sets display
- **THEN** the request SHALL send `thinking = {type: "disabled"}` without display or effort

#### Scenario: Reasoning none on Sonnet 5.5 uses between_tools thinking

- **WHEN** root reasoning is `none` for `global.anthropic.claude-sonnet-5-5`, with or without a partial provider reasoning config
- **THEN** `additionalModelRequestFields.thinking` SHALL equal `{type: "between_tools"}`
- **AND** the request SHALL NOT include a derived reasoning budget or effort
- **AND** the provider SHALL warn `compatibility` for `reasoning`

### Requirement: Native structured output for supported Anthropic models

For JSON schemas, the provider SHALL select native output, a JSON tool or a JSON instruction by effective `structuredOutputMode`. `auto` SHALL use native output only for representable schemas on Anthropic models with reliable native support (strict-tool allowlist minus Sonnet 4.6/Haiku 4.5) and capability, thinking, or Anthropic family; `outputFormat` bypasses it. Outside `jsonTool`, unknown Claude IDs, and models lacking strict tools with caller tools, SHALL use the JSON instruction.

#### Scenario: Native JSON output on supported Anthropic model

- **WHEN** the model supports structured output and `ResponseFormat.Type = json` with a schema
- **THEN** the request body includes `additionalModelRequestFields.output_config.format = {type: "json_schema", schema: <sanitized schema>}` and no synthetic `json` tool

#### Scenario: Native output retains root reference definitions

- **WHEN** a native response schema has a root `$ref` alongside `definitions` or `$defs`
- **THEN** `output_config.format.schema` SHALL keep the reference and recursively sanitize each sibling definition map
- **AND** it SHALL drop all other sibling keywords

#### Scenario: JSON-tool fallback on unsupported model

- **WHEN** a non-Claude model, or a Claude model not routed to the JSON instruction, does not use native structured output, there are no caller tools, and `ResponseFormat.Type = json` with a schema
- **THEN** the provider injects a synthetic tool named `json` with the schema as inputSchema, sets `toolChoice = required`, and translates the tool call into the final text in the response

#### Scenario: Opus 4.7/4.8 structured output with user tools

- **WHEN** Claude Opus 4.7 or 4.8 receives a JSON response schema, at least one user tool, and `auto` mode
- **THEN** the provider keeps the user tools selectable, omits `output_config.format`, and injects the JSON schema instruction into the system prompt

#### Scenario: Unknown Claude structured output uses instruction

- **WHEN** an unknown, future major, or future minor Claude ID (including regional prefixes and explicit Anthropic family) receives a JSON response schema in `auto` mode, with or without thinking or user tools
- **THEN** `output_config.format` is absent, no synthetic `json` tool or forced tool choice is sent, the JSON schema instruction is injected into the system prompt, and caller messages are unchanged
- **AND** a Claude ID is unknown here when it lacks reliable native support and is not a known model with structured-output capability

#### Scenario: Known Claude outside native auto routing keeps JSON tool

- **WHEN** a legacy Claude model receives a JSON response schema in `auto` mode without user tools
- **THEN** the synthetic `json` tool and required choice are emitted; legacy Claude with thinking uses native output

#### Scenario: Claude 5 native output

- **WHEN** Opus 5, Opus 5.5, Sonnet 5, Sonnet 5.5 or Haiku 5.5 receives a representable JSON response schema in `auto` mode, with or without thinking or user tools
- **THEN** `output_config.format` contains the sanitized schema, no synthetic `json` tool is sent, and caller tools are unchanged

#### Scenario: Unrepresentable schema falls back

- **WHEN** a model that would use native output in `auto` receives an open-object, self-referencing, or more-than-ten-optional-property schema
- **THEN** `output_config.format` is absent; a model that accepts forced tool use receives the synthetic `json` tool with required choice, and a model that rejects it receives the JSON schema instruction

### Requirement: Caller tools in the JSON-tool fallback

When Converse selects the JSON-tool fallback, it SHALL filter caller function and provider tools before appending `json` and applying the effective `required` choice. It SHALL drop all caller tools for `none`, retain only tools whose SDK name matches a named `tool` choice, and retain all for `auto`, `required`, or an omitted choice. Normal provider support checks and choice placement SHALL apply to the retained tools.

#### Scenario: Restricted caller choice on an open schema

- **WHEN** Converse selects the JSON-tool fallback with caller tools `lookup` and `unused` and no retained provider tools or explicit parallel disabling
- **THEN** `toolConfig.tools` SHALL contain only `json` for `none`, or `lookup` followed by `json` for a named choice of `lookup`
- **AND** the request SHALL use `toolConfig.toolChoice.any`

#### Scenario: Unrestricted caller choice on an open schema

- **WHEN** Converse selects the JSON-tool fallback with supported caller tools and the caller chooses `auto` or `required`
- **THEN** the request SHALL retain those tools and append `json`, using the effective required choice

### Requirement: Native output schema representability

A schema SHALL be representable for automatic native output unless it has a circular local `$ref` reachable from the root, an open object (`additionalProperties` true or a schema, non-empty `patternProperties`, or object type without `properties` and without `additionalProperties:false`), or more than ten optional properties counted across nested subschemas and at every use of a referenced definition. Unrepresentable schemas SHALL use the route the model takes without native support.

#### Scenario: Optional-property budget

- **WHEN** an otherwise closed schema has ten optional properties, or a definition with five optional properties is referenced twice
- **THEN** native output is used; with eleven optional properties, or six referenced twice, it is not

#### Scenario: Explicit JSON tool on unknown Claude

- **WHEN** an unknown Claude ID receives `structuredOutputMode = jsonTool`, with or without user tools
- **THEN** the synthetic `json` tool and required choice are emitted instead of the JSON instruction

#### Scenario: Thinking does not override native-output rejection

- **WHEN** thinking is enabled for a model that rejects reliable native structured output in `auto`
- **THEN** thinking fields remain enabled while `output_config.format` stays absent

#### Scenario: JSON-tool mode removes supplied format

- **WHEN** `structuredOutputMode = jsonTool` and the caller supplies `additionalModelRequestFields.output_config` with `format` and `effort`
- **THEN** the synthetic `json` tool and required choice are emitted, the supplied `format` is removed, and `effort` is retained; the tool-use response is converted to JSON text in generate and stream

#### Scenario: Explicit output-format override

- **WHEN** an Anthropic model otherwise using a fallback in `auto` receives `structuredOutputMode = outputFormat` with a JSON schema
- **THEN** `output_config.format` contains the sanitized JSON schema and no synthetic JSON tool is added

#### Scenario: Mode namespace precedence

- **WHEN** `amazonBedrock.structuredOutputMode` or legacy `bedrock.structuredOutputMode` is set alongside `anthropic.structuredOutputMode`
- **THEN** the selected Bedrock namespace's setting takes precedence; `anthropic.structuredOutputMode` is only used when the selected Bedrock option does not set a mode
- **AND** the mode is not emitted as a top-level Converse property

#### Scenario: Explicit profile family selects native output

- **WHEN** an application inference-profile ARN uses explicit Anthropic constructor family, JSON schema, and `auto` mode
- **THEN** native JSON output is selected despite the unrecognized profile ID

### Requirement: Explicit Converse Anthropic model family

The Bedrock constructor SHALL allow `WithModelFamily` with the typed Anthropic family setting, without changing the public `provider.LanguageModel` interface. Anthropic identity SHALL also be inferred from an ID containing `anthropic` or from an application inference-profile ARN with an explicitly configured Bedrock reasoning budget; an opaque profile ARN without either signal SHALL NOT be presumed Anthropic.

#### Scenario: Opaque application profile with explicit family

- **WHEN** an opaque application inference-profile ARN is constructed with Anthropic model family
- **THEN** Anthropic thinking, tool preparation and additional response-field paths follow the Anthropic Converse route

#### Scenario: Opaque application profile without Anthropic signal

- **WHEN** an opaque application inference-profile ARN has neither explicit family nor explicitly configured budget
- **THEN** the request does not infer Anthropic-specific thinking or native structured output

### Requirement: Strict tools and effective Anthropic tool choice

The Converse adapter SHALL keep strict-tool support independent of native JSON support. It SHALL omit `strict` when the model disallows strict tools (warning only for `strict:true`), or with a warning when `strict:true` has an object schema lacking nested `additionalProperties:false`. Boolean schemas SHALL be accepted. Unsupported Anthropic web search/fetch provider tools SHALL be filtered with warnings; Anthropic provider-tool choices SHALL route through additional fields.

#### Scenario: Separate Sonnet 4.6 strict and native gates

- **WHEN** a Sonnet 4.6 function tool with nested object schema containing `additionalProperties:false` requests `strict:true` and JSON `auto` response
- **THEN** strict remains on the tool while the JSON response uses the non-native route

#### Scenario: Unsupported strict on newest models

- **WHEN** a Claude model outside the strict-tool allowlist (legacy Claude, dated Claude 4, Opus 4.1/4.5/4.6, Sonnet 4.5/4.6, Haiku 4.5, Opus/Sonnet 5 and 5.5 with optional date and version suffixes, Haiku 5.5), such as Opus 4.7/4.8, Fable 5, Haiku 5, or an unknown Claude ID, requests `strict:false` or `strict:true`
- **THEN** `strict` is omitted; `strict:true` adds an unsupported strict warning identifying the tool, while `strict:false` is omitted silently
- **AND** non-Claude IDs and opaque profiles keep strict support

#### Scenario: Incompatible nested strict schema

- **WHEN** `strict:true` is set but any nested object in `properties`, `patternProperties`, `definitions`, `$defs`, `dependencies`, `items`, `anyOf`, `allOf`, `oneOf`, `if/then/else`, `not`, `contains`, or `propertyNames` lacks `additionalProperties:false`
- **THEN** `strict` is omitted with an unsupported schema-compatibility warning, rather than an error

#### Scenario: Named tool choice keeps the function-tool list

- **WHEN** a Converse or ConverseStream request uses an Anthropic model that accepts forced tool use and the effective tool choice after response-format routing is the tool named `lookup`
- **THEN** `toolConfig.tools` SHALL retain every function tool in caller order, with the same definitions as an `auto` request with the same tool inputs
- **AND** when `anthropic.disableParallelToolUse` is omitted or `true`, `additionalModelRequestFields.tool_choice` SHALL be `{type: "tool", name: "lookup", disable_parallel_tool_use: true}` and `toolConfig.toolChoice` SHALL be absent

#### Scenario: Named tool choice with parallel use explicitly allowed

- **WHEN** an Anthropic model accepts forced tool use, the effective tool choice after response-format routing is the tool named `lookup`, and `anthropic.disableParallelToolUse` is `false`
- **THEN** every function tool SHALL be retained; with only function tools the adapter SHALL emit `toolConfig.toolChoice = {tool: {name: "lookup"}}` instead of an additional-fields choice
- **AND** with supported Anthropic provider tools present, the adapter SHALL retain those definitions and emit the additional-fields choice with `disable_parallel_tool_use:false` instead of `toolConfig.toolChoice`

#### Scenario: Parallel choice replaces Converse choice

- **WHEN** an Anthropic function-tool request has `anthropic.disableParallelToolUse:true` and its effective choice after model-specific fallback is `auto`, `required`, or named tool
- **THEN** `additionalModelRequestFields.tool_choice` contains the equivalent `auto`, `any`, or `tool` type with `disable_parallel_tool_use:true`, while `toolConfig.toolChoice` is absent

#### Scenario: None choice with function-only tools

- **WHEN** choice is `none` with only function tools, outside the JSON-tool fallback
- **THEN** no parallel-disabling choice, Converse tool choice, or tool definitions are sent

#### Scenario: None choice with Anthropic provider tools

- **WHEN** choice is `none` outside the JSON-tool fallback and supported Anthropic provider tools are present, with or without function tools
- **THEN** the supported provider-tool definitions and any accompanying function-tool definitions remain in `toolConfig.tools` with their required betas, but neither `additionalModelRequestFields.tool_choice` nor `toolConfig.toolChoice` is sent

#### Scenario: All tools filtered out

- **WHEN** all configured tools are filtered out as unsupported
- **THEN** no parallel-disabling choice or inactive tool definitions are sent

#### Scenario: JSON response tool and Anthropic provider tools

- **WHEN** JSON-tool fallback retains an Anthropic provider tool after applying caller choice
- **THEN** the retained provider tool keeps its pinned schema and required beta flags, and the effective required choice is emitted in `additionalModelRequestFields.tool_choice`, not `toolConfig.toolChoice`

### Requirement: Converse OpenAI effort routing

The provider SHALL classify OpenAI IDs by anchored `openai.` with optional regional prefix, not arbitrary substring. GPT-OSS SHALL use flat `additionalModelRequestFields.reasoning_effort`; other OpenAI IDs SHALL use nested `additionalModelRequestFields.reasoning.effort`, preserving unrelated reasoning fields. Anthropic SHALL retain family routing; Nova 2 Lite SHALL use `reasoningConfig` with `type: enabled`.

#### Scenario: GPT-OSS versus newer regional OpenAI

- **WHEN** `maxReasoningEffort = medium` is sent to `openai.gpt-oss-120b-1:0` or `us.openai.gpt-5.2`
- **THEN** GPT-OSS sends `reasoning_effort: medium` and the newer OpenAI request sends `reasoning: {effort: medium}`, without sending the other effort shape

#### Scenario: Embedded OpenAI substring is not an OpenAI ID

- **WHEN** a custom model ID embeds `openai.` away from the anchored vendor position
- **THEN** portable reasoning is ignored with an unsupported warning rather than using an OpenAI-specific shape or an unrequested `reasoningConfig`

#### Scenario: Nova 2 Lite receives portable reasoning

- **WHEN** `us.amazon.nova-2-lite-v1:0` receives portable reasoning `medium`
- **THEN** the additional request fields contain `reasoningConfig: {type: "enabled", maxReasoningEffort: "medium"}`

#### Scenario: Other Nova models require explicit reasoning configuration

- **WHEN** `amazon.nova-micro-v1:0` receives portable reasoning `high` without an explicit `reasoningConfig`
- **THEN** no reasoning field is sent and an unsupported warning is returned; with an explicit config its fields are forwarded and merged

### Requirement: Converse Nova 2 Lite high reasoning omits token limits

When a model ID containing `amazon.nova-2-lite-v1:0`, including regional prefixes and system inference-profile ARNs, resolves to `reasoningConfig.type: enabled` with effort `high`, `xhigh`, or `max`, the provider SHALL omit `inferenceConfig.maxTokens` and return an unsupported `maxOutputTokens` warning. Explicit provider `reasoningConfig` fields SHALL take precedence over portable reasoning when resolving that combination.

#### Scenario: High Nova 2 Lite reasoning drops the token limit

- **WHEN** `us.amazon.nova-2-lite-v1:0` receives `maxOutputTokens` with enabled reasoning at effort `high`, including portable `xhigh` or `max` coerced to `high`, or explicit provider `reasoningConfig` effort `high`, `xhigh`, or `max`
- **THEN** unary and streaming requests omit `inferenceConfig.maxTokens` and return an unsupported `maxOutputTokens` warning

#### Scenario: Lower effort or other models keep the token limit

- **WHEN** Nova 2 Lite resolves to effort `low` or `medium` or to non-enabled reasoning, or another model receives high reasoning
- **THEN** the caller's `inferenceConfig.maxTokens` is preserved and no `maxOutputTokens` warning is returned

### Requirement: Converse option merge preserves cache placement

Converse prompt conversion SHALL preserve cache-point placement on system and user/assistant message blocks only when the source message emits native content, and on user, tool-result and assistant content parts only when the source part emits native content. A marker SHALL NOT survive solely because another source in the same merged block emits content.

#### Scenario: Cache point remains at selected message boundary

- **WHEN** a system block and a user or assistant message have cache-point options under `amazonBedrock` or legacy `bedrock`
- **THEN** their cache points remain at the corresponding Converse content boundaries after structured-output and tool routing

#### Scenario: Content part cache point

- **WHEN** a user part, a tool-result part in a tool or assistant message, or an assistant part has cache-point options under `amazonBedrock` or legacy `bedrock`
- **THEN** the cache point immediately follows that part's Converse block, before any message cache point, using `amazonBedrock` when both namespaces set one
- **AND** a part that emits no block, such as unsigned reasoning, empty assistant text or an approval response, contributes no cache point and its options are not parsed

### Requirement: Converse option merge preserves beta precedence

Explicit `anthropicBeta` and required provider-tool betas SHALL override a conflicting raw `additionalModelRequestFields.anthropic_beta` after merging, while unrelated caller fields and derived `output_config.effort` SHALL be preserved unless a selected mode forbids `output_config.format`.

#### Scenario: Explicit beta and tool-required beta win over raw pass-through

- **WHEN** raw `anthropic_beta` conflicts with `anthropicBeta` and a selected provider tool requires a beta
- **THEN** the additional request field carries caller betas followed by tool-required betas instead of the conflicting raw value

### Requirement: Mistral tool call id normalization

For Mistral models on Bedrock, the provider SHALL preserve valid 9-character alphanumeric tool call IDs and deterministically hash incompatible IDs into 9-character base62 values before sending or emitting them. Different IDs sharing an initial prefix SHALL not collapse to the same normalized value in the tested cases.

#### Scenario: Mistral tool call id

- **WHEN** the model ID starts with `mistral.` and a tool call ID contains characters Mistral does not accept
- **THEN** the emitted `toolCallId` is normalized via the same algorithm used by upstream `normalizeToolCallId`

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

### Requirement: Streaming response decoding via Smithy event stream

For `DoStream`, the provider SHALL decode the AWS Smithy event-stream binary response, extracting `(:event-type, JSON payload)` pairs from each frame, and emit corresponding `provider.StreamPart` values on a buffered channel.

#### Scenario: Channel buffer size

- **WHEN** `DoStream` returns a `StreamResult`
- **THEN** the channel buffer is at least 64 elements

#### Scenario: Text delta

- **WHEN** the stream emits `contentBlockDelta` with `delta.text = "foo"` at index `0`
- **THEN** the channel receives a `PartTextDelta` with `Delta: "foo"` and ID derived from block index `0`

#### Scenario: Tool input streaming

- **WHEN** the stream emits `contentBlockStart` with `toolUse{toolUseId, name}` followed by one or more `contentBlockDelta` with `toolUse.input` fragments and a final `contentBlockStop`
- **THEN** the channel receives `PartToolInputStart`, `PartToolInputDelta` for each fragment, and `PartToolInputEnd` carrying the accumulated JSON

#### Scenario: Reasoning delta

- **WHEN** the stream emits `contentBlockDelta` with `delta.reasoningContent.text`
- **THEN** the channel receives a `PartReasoningDelta` with the text fragment

#### Scenario: Finish reason and usage

- **WHEN** the stream emits `messageStop` with `stopReason` followed by `metadata` with `usage`
- **THEN** the channel emits a finish part carrying the mapped unified finish reason and a usage part built from the metadata

#### Scenario: Clean EOF before messageStop

- **WHEN** the response body ends cleanly on a complete frame boundary before a `messageStop` event and no stream error was emitted, including an empty body or a stream containing metadata only
- **THEN** the channel emits exactly one final `PartFinish` with unified reason `interrupted`, no raw reason, and any accumulated usage or provider metadata
- **AND** emitted text, reasoning, tool input and complete tool calls are preserved without a synthetic block end, unfinished tool call, or error

#### Scenario: Clean EOF after messageStop

- **WHEN** the response body ends after `messageStop`, with or without a subsequent `metadata` event
- **THEN** the channel emits one finish carrying the mapped reason and any reported usage
- **AND** an empty stop reason or an unmapped reason such as `model_context_window_exceeded` remains `other` with the received raw reason and does not become a premature-EOF error

#### Scenario: Stream-level exception

- **WHEN** the stream emits a frame whose `:exception-type` is `throttlingException` with a valid exception object
- **THEN** the channel emits a retryable native `PartError`, followed by one finish with unified reason `error`, no raw reason, and disposition `native-failed-finish`, then closes

#### Scenario: Malformed exception payload

- **WHEN** a complete exception frame contains a malformed exception payload
- **THEN** the channel emits a recoverable decode error rather than a native exception
- **AND** a later `messageStop` retains its normal finish mapping; EOF without one does not report a clean interruption

#### Scenario: Mid-stream transport failure

- **WHEN** the stream fails after a 2xx response has begun
- **THEN** the channel emits a final `PartError` with a synthesized retryable `*provider.APICallError` and is then closed

#### Scenario: Context cancellation

- **WHEN** the call's context is cancelled mid-stream
- **THEN** the provider cancels the underlying HTTP request and closes the channel without panicking

### Requirement: Error handling preserves retry semantics

The provider SHALL surface server and transport errors as `*provider.APICallError` with correct `IsRetryable` semantics so `aisdk.StreamText`'s retry layer behaves identically to direct Anthropic provider behavior.

#### Scenario: Throttling is retryable

- **WHEN** the API returns HTTP 429 or a `throttlingException` event
- **THEN** the surfaced `APICallError` has `IsRetryable = true`

#### Scenario: 5xx is retryable

- **WHEN** the API returns HTTP 500 or 503, or an `internalServerException` event
- **THEN** the surfaced `APICallError` has `IsRetryable = true`

#### Scenario: Validation errors are not retryable

- **WHEN** the API returns HTTP 400 or a `validationException` event
- **THEN** the surfaced `APICallError` has `IsRetryable = false`

#### Scenario: Error body decoded into APICallError

- **WHEN** the API returns a JSON error body like `{"message": "...", "type": "ValidationException"}`
- **THEN** the surfaced `APICallError.Message` includes the upstream message and `StatusCode` matches the HTTP status

### Requirement: Registry integration

The Bedrock provider package SHALL expose a constructor returning a value that satisfies `registry.Provider` from `github.com/grafana/ai-sdk/registry`. Consumers MUST be able to register it under any provider id and resolve `<id>:<modelID>` model identifiers.

#### Scenario: Composite ID resolution

- **WHEN** the consumer registers the provider as `"bedrock"` and asks for `"bedrock:anthropic.claude-sonnet-4-5-20250929-v1:0"`
- **THEN** the registry returns a `provider.LanguageModel` whose `ModelID()` is `"anthropic.claude-sonnet-4-5-20250929-v1:0"`

#### Scenario: Compose with middleware

- **WHEN** the consumer composes the provider with `registry.WithLanguageModelMiddleware`
- **THEN** middleware wraps Bedrock provider models the same way it wraps any other provider

### Requirement: Identity reporting

The provider's `Provider()` method SHALL return `"amazon-bedrock"`. Its `ModelID()` SHALL return the exact `modelID` passed to `New(modelID, ...)`.

#### Scenario: Stable provider name

- **WHEN** a consumer calls `Provider()` on a Bedrock model
- **THEN** the returned identifier is `"amazon-bedrock"`, useable for logging and telemetry

#### Scenario: Pass-through model id

- **WHEN** a consumer constructs `bedrock.New("amazon.nova-lite-v1:0")`
- **THEN** `ModelID()` returns `"amazon.nova-lite-v1:0"` verbatim

### Requirement: Converse Claude models that reject forced tool use

For Anthropic Bedrock IDs for Claude Sonnet 5.5, Opus 5.5, Fable 5.1 and Fable 5.2, required choice SHALL become auto; named choice SHALL become auto with only the named tool; each SHALL warn unsupported `toolChoice`. JSON schema responses SHALL use native output in `auto` when the model supports native output and the schema is representable. Otherwise, including in `jsonTool` mode, the provider SHALL use the system JSON instruction instead of the forced JSON tool.

#### Scenario: Required tool choice on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` is called with two function tools and tool choice `required`
- **THEN** `toolConfig.toolChoice` SHALL be `auto` and both tools SHALL be sent
- **AND** an unsupported `toolChoice` warning SHALL be emitted

#### Scenario: Named tool choice on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` is called with tools `weather` and `search` and tool choice `tool` named `search`
- **THEN** `toolConfig.toolChoice` SHALL be `auto` and only `search` SHALL be sent

#### Scenario: JSON response without native output on Sonnet 5.5

- **WHEN** `global.anthropic.claude-sonnet-5-5` receives a JSON schema response with no caller tools and `structuredOutputMode` `jsonTool`
- **THEN** the JSON schema instruction SHALL be injected into the system prompt and no `json` tool or forced tool choice SHALL be sent

#### Scenario: JSON response on regional Opus 5.5 and Fable 5.1 or 5.2

- **WHEN** regional Claude Opus 5.5, Fable 5.1 or Fable 5.2 receives a representable JSON response schema in auto mode
- **THEN** Opus 5.5 SHALL use native output, and Fable 5.1 and Fable 5.2 SHALL use the system JSON instruction without a synthetic tool
- **AND** in jsonTool mode all three SHALL use the system JSON instruction

#### Scenario: between_tools effort limit

- **WHEN** provider options set `reasoningConfig: {type: "between_tools", maxReasoningEffort: "max"}` for `global.anthropic.claude-sonnet-5-5`
- **THEN** `additionalModelRequestFields.thinking` SHALL equal `{type: "between_tools"}` and `output_config.effort` SHALL equal `high`
- **AND** an unsupported warning for `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort` SHALL be emitted

#### Scenario: Claude Sonnet 5 keeps forced tool use

- **WHEN** `anthropic.claude-sonnet-5` is called with tool choice `required`
- **THEN** `toolConfig.toolChoice` SHALL be `any`

### Requirement: Redacted reasoning continuation

The provider SHALL preserve native redactedContent as reasoning metadata under both amazonBedrock and bedrock. Streaming fragments SHALL accumulate per native block and be published as the complete opaque value on reasoning-end. Assistant replay SHALL select signature, then redactedContent, then legacy redactedData, preserving present empty raw values and signed whitespace. Existing public typed string options SHALL remain compatible.

#### Scenario: Fragmented opaque continuation
- **WHEN** one native reasoning block emits multiple redactedContent fragments
- **THEN** its final metadata SHALL contain their concatenation, not merely the last fragment
- **AND** replay SHALL reconstruct the native redactedContent value

### Requirement: Converse text guard qualifier domain

Guard qualifiers SHALL be accepted only on user text parts and SHALL be restricted to `grounding_source`, `query`, and `guard_content`.

#### Scenario: Converse text guard qualifier domain

- **WHEN** guarded user text supplies each of the three valid qualifiers
- **THEN** conversion SHALL preserve the qualifiers under `guardContent.text.qualifiers`; unknown qualifier values SHALL fail before HTTP, and image parts SHALL NOT apply text qualifiers

### Requirement: Converse adaptive Claude family selection

For Bedrock models identified as Anthropic, IDs containing `claude-opus-4-6`, `claude-opus-4-7`, `claude-opus-4-8`, `claude-sonnet-4-6`, `claude-fable-5`, or `claude-sonnet-5` SHALL use adaptive thinking for custom root reasoning other than `none`.

#### Scenario: Converse adaptive Claude family selection

- **WHEN** a Bedrock model identified as Anthropic has root reasoning `high` on each listed adaptive Claude family
- **THEN** the request SHALL use adaptive thinking with effort `high` rather than a derived budget

### Requirement: Converse unknown and legacy Anthropic reasoning fallback

For Bedrock models identified as Anthropic with custom root reasoning other than `none`, unknown `claude-` IDs not matching known/legacy families SHALL use adaptive thinking with a pinned 128000-token maximum. Known older/legacy Claude SHALL use pinned budget-token maxima. Unknown non-Claude Anthropic IDs, including explicitly Anthropic opaque profiles, SHALL use budget thinking with a 4096-token maximum.

#### Scenario: Converse unknown and legacy Anthropic reasoning fallback

- **WHEN** custom root reasoning `high` is supplied for Bedrock models identified as Anthropic with unknown Claude, legacy Claude, and opaque non-Claude profile IDs
- **THEN** the unknown Claude SHALL use adaptive fallback; the legacy Claude and non-Claude profile SHALL use their pinned budget-based fallbacks

### Requirement: Converse adaptive effort mapping

When deriving adaptive effort without an explicit effort override, the provider SHALL send `low`, `medium`, `high`, and `max` as requested in `additionalModelRequestFields.output_config.effort`. It SHALL round `minimal` to `low` and `xhigh` to `high` unless the model supports `xhigh`. A level change SHALL emit a compatibility warning only when the mapped value supplies the effective effort.

#### Scenario: Converse adaptive extra-high effort mapping

- **WHEN** portable reasoning is `xhigh` without explicit effort on Claude Opus 4.7 or Claude Sonnet 4.6
- **THEN** Opus 4.7 SHALL receive `xhigh` without a warning, and Sonnet 4.6 SHALL receive `high` with a compatibility warning

#### Scenario: Fable 5.1, Fable 5.2 and Opus 5.5 effort mapping

- **WHEN** portable reasoning is `xhigh` on Claude Fable 5.1, Fable 5.2 or Opus 5.5 without explicit effort
- **THEN** Converse SHALL send `xhigh` without a mapping warning

### Requirement: Converse explicit reasoning configuration merge

Explicit disabled config SHALL suppress custom reasoning before derivation. Otherwise explicit effort or budget SHALL take precedence over portable derivation, with no diagnostic for an overridden value. Missing type and controls SHALL retain capability-based defaults. Raw `budgetTokens:0` SHALL remain explicit; typed zero SHALL mean omission. Request preparation SHALL NOT mutate caller reasoning config, including provider-default calls.

#### Scenario: Converse explicit reasoning configuration merge

- **WHEN** root reasoning supplies a derived budget and raw config explicitly sets zero, or a typed config leaves budget zero
- **THEN** raw zero SHALL override the budget while typed zero SHALL leave it derived; merged disabled thinking SHALL clear derived budget and effort

#### Scenario: Disabled thinking suppresses unused diagnostics

- **WHEN** custom root reasoning including `none`, `minimal`, `xhigh` or `max` is combined with explicit type `disabled`, budget and effort on models that accept disabled thinking
- **THEN** the request SHALL send only the disabled thinking type, with no budget or effort from that config and no warning from the suppressed reasoning settings
- **AND** the caller config SHALL remain unchanged

#### Scenario: Explicit effort prevents portable mapping diagnostics

- **WHEN** an adaptive Anthropic, Nova 2 Lite or OpenAI model receives portable `minimal`, `xhigh` or `max` with explicit effort `low`
- **THEN** the request SHALL use `low` without portable mapping warnings, filling absent type with `adaptive` for Anthropic or `enabled` for Nova and retaining the output token limit for Nova low effort

#### Scenario: Budget-only override retains enabled type and explicit zero

- **WHEN** a budget-based Anthropic model receives custom reasoning with explicit budget only, including raw zero
- **THEN** thinking SHALL be enabled with that budget, the output token limit SHALL increase by exactly that budget, and overridden budget derivation SHALL emit no diagnostic

#### Scenario: Namespace precedence is preserved

- **WHEN** explicit reasoning config is supplied under either modern or legacy namespace
- **THEN** both SHALL resolve identically; non-null modern options SHALL take complete precedence and absent/null modern options SHALL fall back to legacy

#### Scenario: Provider-default and repeated or concurrent calls preserve ownership

- **WHEN** caller options are reused by sequential or concurrent calls, including omitted/provider-default reasoning and between-tools effort capping
- **THEN** native requests and warnings SHALL remain deterministic and caller options SHALL remain unchanged
- **AND** provider-default reasoning SHALL skip portable derivation and retain explicit effort subject to model limits

### Requirement: Converse disabled Anthropic thinking

Portable `none` and explicit disabled config SHALL send `thinking: {type: "disabled"}` when supported and omit the generated field on Claude 3.5 and earlier. Other models rejecting disabled thinking SHALL use `between_tools` if supported, otherwise `adaptive`. A substitution SHALL warn `unsupported` for explicit `providerOptions.amazonBedrock.reasoningConfig`, or `compatibility` for portable `reasoning`.

#### Scenario: Legacy Claude omits disabled thinking

- **WHEN** Claude 3.5 Sonnet is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** the request SHALL omit the generated thinking field without a reasoning warning

#### Scenario: Explicit disabled normalizes to the Sonnet 5.5 minimum

- **WHEN** root reasoning `none` accompanies explicit type `disabled` on Sonnet 5.5
- **THEN** the request SHALL send between-tools thinking with an unsupported warning and omit the budget and effort removed by custom portable reasoning

#### Scenario: Adaptive fallback from disabled thinking

- **WHEN** Claude Fable 5, Fable 5.1, Fable 5.2 or Opus 5.5, including regional or versioned Bedrock IDs, is called with portable `none` or explicit `reasoningConfig.type = disabled`
- **THEN** the request SHALL use adaptive thinking
- **AND** for portable `none`, it SHALL preserve explicit provider effort or pass-through `output_config.effort` if present, preferring provider effort; otherwise it SHALL default to `low`
- **AND** for explicit disabled thinking, it SHALL NOT invent a default effort

#### Scenario: Incompatible effort is capped at high

- **WHEN** the effective effort is `xhigh` or `max` and thinking either becomes `between_tools` or remains disabled on a model that rejects disabled thinking above high effort
- **THEN** the provider SHALL lower the effort to `high` without dropping unrelated fields from `output_config`
- **AND** it SHALL warn `unsupported` with the feature path for the effective effort, either `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort` or `providerOptions.amazonBedrock.additionalModelRequestFields.output_config.effort`

### Requirement: Converse auto native-output exclusions

Claude Opus 4.7/4.8 and other pinned newest-model strict exclusions SHALL NOT use native output in `auto`, even with thinking. Sonnet 4.6 and Haiku 4.5 SHALL use fallback in `auto` regardless of thinking, retaining independent strict-tool support.

#### Scenario: Converse auto native-output exclusions

- **WHEN** an auto JSON-schema request enables thinking on Opus 4.7/4.8, Sonnet 4.6, or Haiku 4.5
- **THEN** the request SHALL omit native output format and select fallback without disabling supported strict tools

### Requirement: Converse parallel disabling choice location

With `anthropic.disableParallelToolUse` enabled and active Anthropic function/provider tools, the adapter SHALL put the effective choice with `disable_parallel_tool_use:true` in `additionalModelRequestFields.tool_choice`, without conflicting `toolConfig.toolChoice`.

#### Scenario: Converse parallel disabling choice location

- **WHEN** active Anthropic tools use required choice and parallel disabling
- **THEN** exactly the additional-fields choice SHALL be sent with type `any` and `disable_parallel_tool_use:true`

### Requirement: Converse reasoning on OpenAI models

For gpt-oss, derived portable reasoning SHALL use `reasoning_effort` with `none` and `minimal` rounded to `low`, and `xhigh` and `max` rounded to `high`. Rounding SHALL warn `compatibility`. Other OpenAI Converse models SHALL receive the portable level unchanged in `reasoning.effort`.

#### Scenario: Portable none on OpenAI models

- **WHEN** portable reasoning is `none` without an override on gpt-oss or another OpenAI Converse model
- **THEN** gpt-oss SHALL receive `reasoning_effort: "low"` with a compatibility warning
- **AND** the other model SHALL receive `reasoning: {effort: "none"}` without a reasoning warning

### Requirement: Converse reasoning on other model families

On Nova 2 Lite, portable `none` SHALL not derive effort or warn. On non-OpenAI, non-Anthropic models other than Nova 2 Lite, portable reasoning, including `none`, without explicit provider `reasoningConfig` SHALL warn unsupported and SHALL NOT add a reasoning field. Explicit provider `reasoningConfig` SHALL still be forwarded and merged with portable reasoning.

#### Scenario: Converse reasoning on other model families

- **WHEN** Nova Micro receives portable reasoning first without and then with explicit provider reasoning config
- **THEN** the first request SHALL omit reasoning and warn; the second SHALL forward and merge the explicit config

#### Scenario: Portable none on an explicitly configured other model family

- **WHEN** Nova Micro receives portable `none` and an explicit `reasoningConfig` with no effort and no disabled type
- **THEN** the generated reasoning config SHALL use effort `low` with a compatibility warning and replace any pass-through `additionalModelRequestFields.reasoningConfig` object
- **AND** an explicitly present budget, including raw zero, SHALL warn as a non-Anthropic budget and SHALL be forwarded only with type `enabled`

### Requirement: Converse between-tools thinking extension

As a Go extension, `reasoningConfig.type` SHALL accept `between_tools`, sent as `thinking:{type:"between_tools"}` without `display` or `budget_tokens`, and treated as active thinking for sampling removal. It SHALL lower `maxReasoningEffort` `xhigh`/`max` to `high` with unsupported warning feature `providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort`. The registered upstream provider option does not accept this explicit type.

#### Scenario: Converse between-tools thinking extension

- **WHEN** Sonnet 5.5 requests between-tools thinking with display, budget, sampling, and effort `xhigh` or `max`
- **THEN** thinking SHALL contain only its type, sampling SHALL be removed, and effort SHALL be capped to high with the specified warning

### Requirement: Filter inactive tool history before Converse message grouping

The provider SHALL prepare the effective tools before converting the prompt.
When no tools remain active, it SHALL remove tool-call and tool-result parts from
non-system source messages, discard messages made empty by that filtering, and
then group the remaining messages. It SHALL emit the existing `toolContent`
warning once when tool content is removed and SHALL NOT mutate the caller's
prompt. A synthetic JSON response tool counts as active; native JSON output
without active tools does not.

#### Scenario: Final response after a disabled tool loop

- **WHEN** tool calls and a cached tool-result message occur between user messages and no prepared tools remain active
- **THEN** the request SHALL combine the surviving adjacent user messages
- **AND** the cache point owned by the removed tool-result message SHALL be omitted
- **AND** cache points on surviving source content SHALL preserve their placement and TTL

#### Scenario: Content is ignored during conversion

- **WHEN** an assistant source contains only unsigned reasoning or approval bookkeeping, or a user/tool source contains only approval bookkeeping
- **THEN** that source SHALL contribute neither native content nor a cache point
- **AND** an unsupported system-only source SHALL likewise contribute no cache point while retaining its unsupported-content warning

#### Scenario: Preserve conversion boundaries

- **WHEN** inactive tool filtering removes the last part or message of the prompt
- **THEN** assistant prefill trimming SHALL use the resulting source positions
- **AND** other ignored content SHALL retain the existing source-position trimming rules
- **AND** provider options on a wholly removed tool message SHALL NOT be parsed, while retained messages SHALL retain existing option validation

### Requirement: Bedrock raw stream chunks mirror upstream

When raw chunks are requested, each event-stream frame SHALL produce a raw part whose value is the frame's JSON payload without the AWS padding field `p`, wrapped under its event type, or under its exception type for exception frames. Payloads that are not JSON objects, or frames with no type, SHALL be forwarded unchanged.

#### Scenario: Event frame
- **WHEN** a `messageStop` event frame with payload `{"stopReason":"end_turn","p":"abc"}` is decoded with raw chunks requested
- **THEN** the raw value SHALL be `{"messageStop":{"stopReason":"end_turn"}}`

#### Scenario: Exception frame
- **WHEN** a `throttlingException` exception frame with payload `{"message":"rate limited"}` is decoded with raw chunks requested
- **THEN** the raw value SHALL be `{"throttlingException":{"message":"rate limited"}}`

### Requirement: Bedrock tool input parts are identified by id

`tool-input-start` SHALL carry the tool call `id` and the tool name, and SHALL NOT carry a separate tool call ID field.

#### Scenario: Tool use block
- **WHEN** a Converse tool-use block starts
- **THEN** the `tool-input-start` part SHALL carry `id` and `toolName` only

### Requirement: Custom tool-result content rejection
When tools remain active after tool preparation, the Bedrock Converse adapter SHALL reject user-, tool- or assistant-role tool-result content containing a custom entry before any HTTP request. The error SHALL wrap the provider unsupported-functionality sentinel and name the unsupported tool content type, instead of dropping the entry with a warning. Bedrock Mantle SHALL keep its existing warning.

#### Scenario: Custom tool-result entry
- **WHEN** DoGenerate or DoStream with active tools receives tool-result content with text and custom entries
- **THEN** the call SHALL fail with zero HTTP requests and the error SHALL satisfy errors.Is for the unsupported-functionality sentinel

#### Scenario: No active tools
- **WHEN** a request has no tools, or its tools are removed by `toolChoice: none`, and its tool results contain a custom entry
- **THEN** the tool content SHALL be filtered as today without rejection, matching upstream filtering before conversion

#### Scenario: Other unsupported content keeps existing behavior
- **WHEN** tool-result content contains only text and file entries, including file entries the adapter already warns about
- **THEN** the existing conversion and warnings SHALL remain unchanged

#### Scenario: Mantle keeps its warning
- **WHEN** a Bedrock Mantle Responses model receives tool-result content with a custom entry
- **THEN** it SHALL keep the existing `unsupported tool content part type: custom` warning rather than rejecting

### Requirement: Existing unsupported conversion errors carry the sentinel
Bedrock Converse prompt-conversion errors whose registered upstream counterpart throws UnsupportedFunctionalityError SHALL wrap the provider unsupported-functionality sentinel, keeping their existing message text as the prefix and their pre-I/O timing. This covers provider-reference file parts, non-S3 file URLs, and unsupported image, video and file media types. Existing warnings SHALL remain warnings.

#### Scenario: Unsupported user file data source
- **WHEN** a user file part carries a non-S3 URL or a provider reference, or an unsupported image, video or document media type
- **THEN** conversion SHALL fail before any HTTP request with an error satisfying errors.Is for the sentinel whose message starts with the existing message

#### Scenario: Warning sites unchanged
- **WHEN** a request hits an existing Bedrock warning, such as separated system messages or unsupported tool-result file data
- **THEN** the adapter SHALL keep warning and SHALL NOT return an error

### Requirement: Converse request metadata

The provider SHALL expose optional string-to-string request metadata as `BedrockOptions.RequestMetadata` and accept equivalent raw options. Both Converse APIs SHALL send it at the request top level as `requestMetadata`, with nil omitted and empty maps retained. Selected raw metadata SHALL be validated before HTTP without exposing its contents in errors. Application metadata keys SHALL be preserved as supplied.

#### Scenario: Typed and raw string metadata

- **WHEN** a caller supplies string request metadata using typed or raw options in either supported namespace
- **THEN** both generation and streaming requests include the same top-level requestMetadata object

#### Scenario: Omitted and empty metadata

- **WHEN** request metadata is absent or a typed map is nil
- **THEN** requestMetadata is absent from the request
- **AND** an explicitly empty map is instead serialized as an empty object

#### Scenario: Modern namespace selects the entire option object

- **WHEN** modern options are present with an empty metadata map or no metadata field and legacy options contain metadata
- **THEN** the selected modern options determine metadata presence without merging legacy values
- **AND** absent or null modern options instead permit legacy metadata

#### Scenario: Malformed metadata fails locally

- **WHEN** the selected raw requestMetadata is null, is not an object, or contains a non-string value including null
- **THEN** generation and streaming fail before HTTP
- **AND** the error names requestMetadata without exposing metadata keys or values

#### Scenario: Ordinary JSON member matching

- **WHEN** a caller supplies a canonical raw `requestMetadata` object or serializes typed options with metadata
- **THEN** the option field is named `requestMetadata`, and ordinary JSON decoding preserves the application keys inside the map

#### Scenario: SDK does not add service limits

- **WHEN** a string record exceeds sixteen entries or contains keys or values longer than 256 characters
- **THEN** the SDK SHALL preserve the record without adding entry-count or string-length validation beyond the registered upstream schema

### Requirement: Non-streaming Converse text projection

For each Converse response block in wire order, `DoGenerate` SHALL emit one text part for non-null direct `text`, including an empty string. If direct text is absent or null, it SHALL emit one part per non-null `citationsContent.content[].text` in fragment order, retaining empty strings. This projection SHALL NOT emit citation metadata or sources.

#### Scenario: Text is present alongside citation fragments

- **WHEN** a response block contains direct text and citation text fragments
- **THEN** only the direct text is emitted from those fields, even if it is empty

#### Scenario: Citation fragments supply the answer

- **WHEN** direct text is absent or null and the citation content contains text fragments
- **THEN** each non-null text fragment produces its own part in order, and fragments with missing or null text produce no part

#### Scenario: Present empty text separates reasoning

- **WHEN** an empty text block occurs between two signed reasoning blocks
- **THEN** the text part stays between the reasoning parts and their signatures are preserved

#### Scenario: JSON instruction text is split across blocks

- **WHEN** the JSON instruction route receives an object split across direct text and citation text fragments
- **THEN** the text parts share a single object extractor for the response and retain their order

### Requirement: Converse Amazon Ergo effort routing

For non-Anthropic model IDs containing `amazon.ergo-1.0`, the provider SHALL send resolved effort under `additionalModelRequestFields.reasoning.effort`, preserving unrelated reasoning fields. Portable `none` and `minimal` SHALL map to `low` with a compatibility warning; `low`, `medium`, `high`, `xhigh` and `max` SHALL remain unchanged. Explicit reasoning configuration SHALL retain the existing precedence rules.

#### Scenario: Registered and profile Ergo IDs

- **WHEN** `us.amazon.ergo-1.0`, `global.amazon.ergo-1.0` or an inference-profile ARN containing `amazon.ergo-1.0` receives portable effort from low through max
- **THEN** the request SHALL send that effort nested under `reasoning`, preserving `reasoning.summary`
- **AND** neither `reasoning_effort` nor `reasoningConfig` SHALL be introduced

#### Scenario: Ergo cannot disable portable reasoning

- **WHEN** Ergo receives portable `none` or `minimal` without an explicit effort override
- **THEN** it SHALL send `reasoning.effort: low` and one compatibility warning for `reasoning` with details `reasoning "none" is not directly supported by this model. mapped to effort "low".` or the corresponding `minimal` text

#### Scenario: Explicit configuration and absent reasoning

- **WHEN** Ergo receives explicit `reasoningConfig.maxReasoningEffort` together with portable reasoning
- **THEN** the explicit effort SHALL win without a derived compatibility warning
- **AND** explicitly disabled configuration with portable reasoning SHALL omit derived effort

#### Scenario: No requested effort

- **WHEN** Ergo has no reasoning setting or uses provider-default reasoning without an explicit effort
- **THEN** no effort field SHALL be introduced

#### Scenario: Advisory catalog

- **WHEN** the caller lists Bedrock model IDs
- **THEN** the advisory list SHALL include `us.amazon.ergo-1.0` and `global.amazon.ergo-1.0`

### Requirement: Converse rejected-setting warning text

Ergo SHALL omit temperature, topP and stop sequences. Every setting rejected by the model-specific Converse setting policy, including existing OpenAI rejections, SHALL produce an unsupported warning for that feature with details `<feature> is not supported by this model on the Converse API`.

#### Scenario: Ergo request settings

- **WHEN** Ergo receives temperature, topP, stop sequences, max output tokens and topK
- **THEN** the first three SHALL be omitted with exact rejection warnings while max tokens and topK remain

#### Scenario: Other model behavior

- **WHEN** Nova receives ordinary supported sampling settings or an OpenAI model receives a setting it rejects
- **THEN** Nova SHALL keep those settings and OpenAI SHALL retain its existing omission policy with the corrected common warning text
