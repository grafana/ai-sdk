## MODIFIED Requirements

### Requirement: OTel span shape

Middleware SHALL emit exactly one span of its own: `aisdk.hooks.preflight`. The protocol-specific generation span with `gen_ai.*` and `agento11y.generation.id` SHALL remain owned by the client via `StartGeneration` / `StartStreamingGeneration`; middleware SHALL NOT wrap or duplicate it. Its own attributes SHALL use `aisdk.hooks.` except `gen_ai.*`, never `agento11y.*` or former product namespaces.

#### Scenario: Allow decision sets aisdk.hooks.result

- **WHEN** `EvaluateHook` returns an allow decision
- **THEN** the `aisdk.hooks.preflight` span SHALL have attribute `aisdk.hooks.result = "allow"`

#### Scenario: Deny decision sets rule ID

- **WHEN** `EvaluateHook` returns a deny decision with rule ID "rule-42"
- **THEN** the `aisdk.hooks.preflight` span SHALL have attributes `aisdk.hooks.result = "deny"` and `aisdk.hooks.rule_id = "rule-42"`

#### Scenario: Transform decision records the action

- **WHEN** `EvaluateHook` returns a transform decision carrying an action
- **THEN** the `aisdk.hooks.preflight` span SHALL have attribute `aisdk.hooks.result = "transform"`
- **AND** it SHALL carry `aisdk.hooks.action` with that decision's action

#### Scenario: Span shape is covered by tests

- **WHEN** the module's test suite runs
- **THEN** at least one test SHALL assert the span name and all three decision attribute keys through an OpenTelemetry span recorder

#### Scenario: Hook span carries owned decision and semantic attributes
- **WHEN** ai-sdk opens `aisdk.hooks.preflight`
- **THEN** it SHALL carry `gen_ai.provider.name` and `gen_ai.request.model`, also set by agento11y on its generation span
- **AND** decision keys SHALL be `aisdk.hooks.result` (string: `"allow"`, `"deny"`, `"transform"`), `aisdk.hooks.action` (string), and `aisdk.hooks.rule_id` (string, present only on deny)
- **AND** `aisdk.hooks.*` keys SHALL be ai-sdk-owned; agento11y neither produces nor reads them

#### Scenario: Generation errors belong to the client span
- **WHEN** generation calls encounter an error
- **THEN** it SHALL reach the trace through `recorder.SetCallError(err)`, which agento11y stamps as `error.type` and `error.category` on its own span
- **AND** middleware SHALL NOT emit its own generation-call error attributes

#### Scenario: Client selects experimental OTel generation export

- **GIVEN** a resolved SDK client configured for experimental OTel export with explicit tracer and meter providers
- **WHEN** a valid unary or streaming generation completes and the sampler records and samples it
- **THEN** one client span SHALL carry the string marker `agento11y.record="true"` and the generation ID in the caller's trace
- **AND** the middleware SHALL use the same recorder for native and OTel clients and SHALL NOT send a second generation, flush per call, or shut down the caller's providers

#### Scenario: Call fails before returning a result or stream

- **WHEN** the provider returns an immediate error
- **THEN** the middleware SHALL apply the final generation filter to the mapped request without response identity, output or finish reason and record the original error
- **AND** if the mapped request fails SDK generation validation, the middleware SHALL apply the filter to the requested model alone so the recorder can retain the seeded identity and provider error
- **AND** the SDK content capture mode SHALL govern exported request content

#### Scenario: Capture and sampling belong to the client

- **WHEN** a caller supplies approved context fields under provided-only recording and selects metadata-only OTel capture
- **THEN** generation spans SHALL omit system, input, output and tool-definition documents while permitting approved metadata and tags
- **AND** a dropping trace sampler SHALL suppress the generation span independently of metric recording
