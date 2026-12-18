# provider-v4-core-types Specification

## Purpose
Define the core Go provider types for the registered LanguageModelV4 contract, including token usage, finish reasons, warnings, and stream metadata.

## Requirements

### Requirement: V4 Usage type with nested token structs
The `Usage` type SHALL have two nested struct fields `InputTokens` (type `InputTokenUsage`) and `OutputTokens` (type `OutputTokenUsage`), plus an optional `Raw` field (`json.RawMessage`). The `TotalTokens` top-level field SHALL NOT exist. The `InputTokenDetails` and `OutputTokenDetails` types SHALL NOT exist.

#### Scenario: Usage struct shape matches V4
- **WHEN** a provider constructs a `Usage` value
- **THEN** it SHALL set `InputTokens.Total` and `OutputTokens.Total` for the token counts, and optionally set detail fields (`InputTokens.NoCache`, `InputTokens.CacheRead`, `InputTokens.CacheWrite`, `OutputTokens.Text`, `OutputTokens.Reasoning`)

#### Scenario: Usage JSON serialization uses camelCase nested keys
- **WHEN** a `Usage` value is serialized to JSON
- **THEN** it SHALL produce `{"inputTokens":{"total":...},"outputTokens":{"total":...}}` with camelCase keys and `omitempty` on all optional `*int` fields

#### Scenario: Usage with no detail fields
- **WHEN** a provider only knows total input and output token counts
- **THEN** it SHALL set only `InputTokens.Total` and `OutputTokens.Total`, and all other `*int` fields SHALL be nil

#### Scenario: Usage with cache token details
- **WHEN** a provider returns cache usage information (e.g. Anthropic cache_read/cache_creation)
- **THEN** it SHALL set `InputTokens.CacheRead` and `InputTokens.CacheWrite` on the `InputTokenUsage` struct

### Requirement: InputTokenUsage struct
The `InputTokenUsage` type SHALL have fields: `Total *int`, `NoCache *int`, `CacheRead *int`, `CacheWrite *int`. All fields SHALL be `*int` with `omitempty` JSON tags.

#### Scenario: InputTokenUsage fields
- **WHEN** `InputTokenUsage` is defined
- **THEN** it SHALL have exactly four `*int` fields: `Total` (json:"total"), `NoCache` (json:"noCache"), `CacheRead` (json:"cacheRead"), `CacheWrite` (json:"cacheWrite")

### Requirement: OutputTokenUsage struct
The `OutputTokenUsage` type SHALL have fields: `Total *int`, `Text *int`, `Reasoning *int`. All fields SHALL be `*int` with `omitempty` JSON tags.

#### Scenario: OutputTokenUsage fields
- **WHEN** `OutputTokenUsage` is defined
- **THEN** it SHALL have exactly three `*int` fields: `Total` (json:"total"), `Text` (json:"text"), `Reasoning` (json:"reasoning")

### Requirement: Usage aggregation sums nested totals
The `aggregateUsage` function SHALL sum every `InputTokens` and `OutputTokens` field across steps. `InputTokens.Total` and `OutputTokens.Total` SHALL always be set, with an unreported total treated as zero. A breakdown field (`NoCache`, `CacheRead`, `CacheWrite`, `Text`, `Reasoning`) SHALL be nil when no step reported it. Upstream returns `undefined` for an unreported total; Go keeps totals non-nil.

#### Scenario: Aggregate usage across multiple steps
- **WHEN** two steps have `InputTokens.Total` of 100 and 200, and `OutputTokens.Total` of 50 and 75
- **THEN** the aggregated usage SHALL have `InputTokens.Total` of 300 and `OutputTokens.Total` of 125

#### Scenario: Aggregate usage with nil totals
- **WHEN** a step has nil `InputTokens.Total`
- **THEN** it SHALL be treated as zero in the aggregation sum

#### Scenario: Aggregate usage breakdowns
- **WHEN** one step reports `CacheRead` of 800 and another reports `CacheRead` of 1000 and `CacheWrite` of 200
- **THEN** the aggregated usage SHALL have `CacheRead` of 1800 and `CacheWrite` of 200
- **AND** breakdown fields no step reported SHALL be nil

### Requirement: FinishReason as struct with Unified and Raw
The `FinishReason` type SHALL be a struct with two fields: `Unified` (type `UnifiedFinishReason`) and `Raw` (type `string`). The `UnifiedFinishReason` type SHALL be a `string` type alias with constants: `stop`, `length`, `content-filter`, `tool-calls`, `error`, `interrupted`, `other`. `interrupted` reports a provider stream that ended without a completion signal; its output may be incomplete.

#### Scenario: FinishReason struct shape
- **WHEN** a provider returns a finish reason
- **THEN** it SHALL construct `FinishReason{Unified: <mapped-value>, Raw: <provider-native-string>}`

#### Scenario: FinishReason constants
- **WHEN** code references finish reason constants
- **THEN** it SHALL use `UnifiedFinishReason` typed constants: `FinishReasonStop`, `FinishReasonLength`, `FinishReasonContentFilter`, `FinishReasonToolCalls`, `FinishReasonError`, `FinishReasonInterrupted`, `FinishReasonOther`

#### Scenario: FinishReason JSON serialization
- **WHEN** a `FinishReason` is serialized to JSON
- **THEN** it SHALL produce `{"unified":"stop","raw":"end_turn"}` with the raw field omitted when empty

#### Scenario: ToolChoice field uses ToolChoiceType
- **WHEN** `ToolChoice` is defined in `provider/types.go`
- **THEN** its `Type` field SHALL be typed as `ToolChoiceType`, not bare `string`

#### Scenario: Warning field uses WarningType
- **WHEN** `Warning` is defined in `provider/types.go`
- **THEN** its `Type` field SHALL be typed as `WarningType`, not bare `string`

#### Scenario: ToolResultContentValue field uses ToolResultContentType
- **WHEN** `ToolResultContentValue` is defined in `provider/types.go`
- **THEN** its `Type` field SHALL be typed as `ToolResultContentType`, not bare `string`

#### Scenario: ReasoningEffort typed constants
- **WHEN** reasoning effort constants are defined in `provider/types.go`
- **THEN** they SHALL be typed as `ReasoningEffort`, not untyped `string`

#### Scenario: CallOptions.Reasoning uses ReasoningEffort value
- **WHEN** `CallOptions` is defined in `provider/language_model.go`
- **THEN** its `Reasoning` field SHALL be `ReasoningEffort`, not a pointer or bare string
- **AND** the zero value SHALL mean provider default

#### Scenario: ResponseFormat field uses ResponseFormatType
- **WHEN** `ResponseFormat` is defined in `provider/language_model.go`
- **THEN** its `Type` field SHALL be typed as `ResponseFormatType`, not bare `string`

#### Scenario: GenerateContentPart field uses GenerateContentType
- **WHEN** `GenerateContentPart` is defined in `provider/language_model.go`
- **THEN** its `Type` field SHALL be typed as `GenerateContentType`, not bare `string`

#### Scenario: GenerateContentPart.SourceType uses SourceType
- **WHEN** `GenerateContentPart` is defined in `provider/language_model.go`
- **THEN** its `SourceType` field SHALL be typed as `SourceType`, not bare `string`

### Requirement: RawFinishReason removed from all types
No struct in the codebase SHALL have a standalone `RawFinishReason` field. This applies to `StreamPart` (provider), `StepResult`, `StreamFinishStep`, and `StreamFinish` (orchestration). The raw finish reason SHALL be carried exclusively inside `FinishReason.Raw`.

#### Scenario: StreamPart finish with raw reason
- **WHEN** a provider emits a PartFinish stream part
- **THEN** it SHALL set `StreamPart.FinishReason` to a `FinishReason` struct containing both the unified and raw values

#### Scenario: Orchestration types carry FinishReason struct
- **WHEN** `StepResult`, `StreamFinishStep`, or `StreamFinish` report a finish reason
- **THEN** each SHALL have a `FinishReason` field of type `provider.FinishReason` (struct) and SHALL NOT have a separate `RawFinishReason` field

#### Scenario: Orchestration reads raw finish reason
- **WHEN** the orchestration layer needs the raw finish reason
- **THEN** it SHALL read `FinishReason.Raw` instead of a standalone `RawFinishReason` field

### Requirement: SSE wire format preserves string finish reason
The `UIMessageChunk.FinishReason` field SHALL remain a `string` type. It SHALL be populated with the `Unified` value from the `FinishReason` struct.

#### Scenario: SSE finish chunk serialization
- **WHEN** a `StreamFinish` event is converted to a `UIMessageChunk`
- **THEN** the chunk's `FinishReason` field SHALL be `string(finishReason.Unified)`

### Requirement: ProviderMetadata type replaces Metadata
The type `Metadata` SHALL be renamed to `ProviderMetadata`. All fields currently typed as `Metadata` SHALL use `ProviderMetadata` as their type. The `GenerateResult.Metadata` field SHALL be renamed to `GenerateResult.ProviderMetadata`.

#### Scenario: Type definition
- **WHEN** `ProviderMetadata` is defined in `provider/types.go`
- **THEN** it SHALL be `type ProviderMetadata map[string]json.RawMessage`

#### Scenario: Field naming consistency
- **WHEN** any struct has a field for provider metadata
- **THEN** the field SHALL be named `ProviderMetadata` and typed `ProviderMetadata` (or `provider.ProviderMetadata` from external packages)

### Requirement: ResponseMetadata slimmed to ID, Timestamp, ModelID

The `provider.ResponseMetadata` struct SHALL contain `ID string`, `Timestamp time.Time`, `ModelID string`, and `Provider string`. The `Headers` and `Body` fields SHALL NOT exist on `ResponseMetadata`. The `Provider` field SHALL be optional (`omitempty`) and carry the identifier of the provider that served the request (e.g. `anthropic`, `anthropic.vertex`).

#### Scenario: ResponseMetadata struct shape
- **WHEN** `ResponseMetadata` is defined in `provider/language_model.go`
- **THEN** it SHALL have exactly four fields: `ID`, `ModelID`, `Provider`, `Timestamp`

#### Scenario: Provider constructs ResponseMetadata
- **WHEN** a provider returns response metadata
- **THEN** it SHALL construct `ResponseMetadata{ID: ..., ModelID: ..., Provider: ...}` without Headers or Body

#### Scenario: ResponseMetadata JSON omits empty provider
- **WHEN** a `ResponseMetadata` value with an empty `Provider` is serialized to JSON
- **THEN** the `provider` key SHALL be omitted (`omitempty`), preserving backward compatibility with existing payloads

### Requirement: GenerateResponse type for result-level response
A `GenerateResponse` type SHALL exist that embeds `ResponseMetadata` and adds `Headers map[string]string` and `Body json.RawMessage`. The `GenerateResult.Response` field SHALL be `*GenerateResponse`.

#### Scenario: GenerateResponse struct shape
- **WHEN** `GenerateResponse` is defined
- **THEN** it SHALL embed `ResponseMetadata` and add `Headers map[string]string` and `Body json.RawMessage` fields

#### Scenario: GenerateResult uses GenerateResponse
- **WHEN** `GenerateResult` is defined
- **THEN** its `Response` field SHALL be `*GenerateResponse` (not `*ResponseMetadata`)

### Requirement: StreamResult response unchanged
The `StreamResult.Response` field SHALL remain `*ResponseHeaders` (containing only `Headers map[string]string`). This is already V4-aligned.

#### Scenario: StreamResult response type
- **WHEN** `StreamResult` is defined
- **THEN** its `Response` field SHALL be `*ResponseHeaders`

### Requirement: specificationVersion returns v4
The `SpecificationVersion()` method on all `LanguageModel` implementations SHALL return `"v4"`.

#### Scenario: Anthropic provider version
- **WHEN** `SpecificationVersion()` is called on the Anthropic model
- **THEN** it SHALL return `"v4"`

#### Scenario: Fallback model version
- **WHEN** `SpecificationVersion()` is called on a fallback model
- **THEN** it SHALL delegate to the first candidate and return its version

### Requirement: Served provider is exposed on response metadata

Providers SHALL set the served provider identifier on the response metadata for both the generate and stream paths so that consumers (e.g. metrics) can attribute a call to the provider that actually handled it, including after a fallback switches candidates.

#### Scenario: Generate path carries provider
- **WHEN** a provider returns a `GenerateResult`
- **THEN** `GenerateResult.Response.Provider` SHALL be set to the provider that served the request

#### Scenario: Stream path carries provider
- **WHEN** a provider emits a `PartResponseMeta` stream part
- **THEN** `StreamPart.Provider` SHALL be set to the provider that served the request

#### Scenario: Orchestration exposes served provider
- **WHEN** `StreamText` processes a `PartResponseMeta` stream part
- **THEN** it SHALL copy `StreamPart.Provider` into the step's `ResponseMetadata.Provider`, and `StreamTextResult.Response()` SHALL report that provider

#### Scenario: Fallback forwards served provider without modification
- **WHEN** a `fallback.Model` fails over to a non-primary candidate and that candidate serves the request
- **THEN** the response/stream metadata SHALL carry the serving candidate's provider, because the fallback wrapper forwards the candidate's output verbatim

### Requirement: Stream part JSON follows the V4 shape

Serializing a stream part SHALL emit `warnings` on `stream-start`, as an empty array when there are none, and SHALL encode a response timestamp as UTC with milliseconds, like JavaScript's `Date#toISOString`.

#### Scenario: Stream start without warnings
- **WHEN** a `stream-start` part with no warnings is serialized
- **THEN** the JSON SHALL be `{"type":"stream-start","warnings":[]}`

#### Scenario: Response timestamp
- **WHEN** a `response-metadata` part with a valid nonzero, non-UTC timestamp is serialized
- **THEN** the JSON `timestamp` SHALL be the same instant in UTC with exactly three fractional digits and a `Z` suffix

#### Scenario: Timestamp presence and validation
- **WHEN** a stream part is serialized
- **THEN** a zero timestamp SHALL be omitted without validation; an invalid nonzero timestamp SHALL fail encoding

#### Scenario: Source metadata precedence
- **WHEN** a source stream part is serialized
- **THEN** nonempty metadata on its nested source SHALL replace flat provider metadata without validating the discarded value; otherwise flat provider metadata SHALL be used
- **AND** malformed selected metadata SHALL fail encoding

### Requirement: Provider stream disposition identifies explicit failure evidence

Provider-domain `StreamPart` SHALL carry an optional typed `Disposition` under JSON `disposition`. `fatal-stream-failure` SHALL occur only on an error part; `native-failed-finish` SHALL occur only on a finish part. Absence SHALL make no assertion. The disposition SHALL remain separate from origin, retryability, and mapped finish reason. UI and Gateway public transports SHALL NOT expose a new disposition field.

#### Scenario: Provider reports a fatal local processing or read failure
- **WHEN** a producer cannot continue processing its input after handoff
- **THEN** it SHALL attach `fatal-stream-failure` to its error part and retain the available cause
- **AND** later cleanup parts SHALL NOT invalidate the evidence of failure

#### Scenario: Native failing finish has a successful-looking projected reason
- **WHEN** a recognized native failed completion projects a reason such as `length`
- **THEN** the finish SHALL carry `native-failed-finish` without rewriting its reason or usage
- **AND** the finish alone SHALL NOT invent an error event

#### Scenario: Ordinary error event
- **WHEN** a producer reports a provider error event or an isolated recoverable decoding error
- **THEN** the event SHALL have no fatal disposition regardless of retryability or origin

#### Scenario: SDK-domain forwarding and serialization
- **WHEN** a provider part crosses a pass-through wrapper or SDK-domain JSON round-trip
- **THEN** a present disposition SHALL survive the round-trip without changing the part discriminator
- **AND** SDK-domain JSON serialization and decoding SHALL reject an invalid disposition or a marker on the wrong part type

### Requirement: Payload-free provider ping

A streaming model SHALL be able to emit a `ping` part as a transient keep-alive, distinct from raw capture and model output.

#### Scenario: Encode a provider ping

- **WHEN** a provider emits a ping
- **THEN** its V4 JSON representation SHALL be `{"type":"ping"}`
