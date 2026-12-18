# conformance-testing Specification

## Purpose

Define provider conformance fixture formats, provider-independent core UI lifecycle goldens, replay/generation tooling, and exact UI message chunk comparison behavior for validating Go SDK behavior against upstream TypeScript SDK output.

## Requirements

### Requirement: Fixture format
Upstream and legacy streaming fixtures SHALL use `.chunks.txt` files with one JSON object per provider event and no wire framing. Replay SHALL add transport framing without altering the fixture files. New HTTP SSE captures SHALL use the verbatim SSE format.

#### Scenario: Single-step fixture
- **WHEN** a streaming test case has one provider response
- **THEN** the fixture is stored as `input.chunks.txt` or `input.sse` in the test case directory

#### Scenario: Multi-step fixture
- **WHEN** a test case involves multiple `DoStream` calls (multi-step tool calling)
- **THEN** each step's provider response is stored in a contiguous numbered sequence, using the same suffix throughout

#### Scenario: Fixture line format
- **WHEN** a `.chunks.txt` fixture is read
- **THEN** each non-empty line parses as a valid JSON object representing a provider streaming event (e.g., Anthropic's `message_start`, `content_block_delta`, etc.)

### Requirement: Fixture categories

The system SHALL support provider `upstream/` fixtures copied from Vercel AI SDK and locally controlled `recorded/` fixtures captured from real APIs or deterministically derived from captured payloads for transport failures that cannot be recorded reliably. Both SHALL share the `config.yaml` schema. `record.mts` SHALL operate only on `recorded/`; `generate.mts` SHALL operate on both.

#### Scenario: Upstream fixture
- **WHEN** a fixture is copied from the Vercel AI SDK
- **THEN** it is placed under `<provider>/upstream/<test-name>/` with a `config.yaml` that does not include a `prompt` field

#### Scenario: Recorded fixture
- **WHEN** a fixture is captured by the recording tool
- **THEN** it is placed under `<provider>/recorded/<test-name>/` with a `config.yaml` that includes a `prompt` field for re-recording

#### Scenario: Derived transport-failure fixture
- **WHEN** a deterministic truncation or transport failure cannot be captured reliably from a live provider
- **THEN** a valid captured provider payload MAY be shortened or otherwise minimally derived under `<provider>/recorded/<test-name>/`
- **AND** upstream expected output is regenerated from that derived input

#### Scenario: Bulk-copy upstream fixtures
- **WHEN** upstream fixtures are copied from a Vercel SDK provider package
- **THEN** they are placed under `<provider>/upstream/` with each test case in its own subdirectory, and `config.yaml` files are added per test case

#### Scenario: Upstream fixture index
- **WHEN** upstream fixtures exist for a provider
- **THEN** `<provider>/upstream/INDEX.yaml` SHALL map each known upstream fixture name to its local test case directory (if imported) or `null` (if not yet imported), providing a single view of import coverage

### Requirement: Derived transport-failure provenance

Derived transport-failure fixtures SHALL preserve valid provider event shapes and SHALL document their synthetic condition through the test case name and configuration.

#### Scenario: Derived transport-failure provenance
- **WHEN** a captured payload is minimally derived to reproduce a transport failure
- **THEN** its event shapes SHALL remain valid and its name and configuration SHALL document the synthetic condition

### Requirement: Test case configuration

Each provider-backed test case SHALL contain `config.yaml` declaring replay configuration with required string `model`. Provider SHALL be inferred from parent directories, not YAML. Go SHALL marshal each YAML provider namespace value to JSON and wrap it as `provider.RawProviderOption` for typed `StreamText` options. Go and TypeScript SHALL support equivalent ordered `messages` for system, user, assistant and tool roles, enabling continuation snapshots without another model step.

#### Scenario: Replay configuration keys and defaults
- **WHEN** the replay configuration schema is inspected
- **THEN** it SHALL require `model` (string) and optionally support:
- `system`
- `prompt` (string, for recording and documentation)
- `messages` (ordered role/content entries) and persisted `uiMessages`
- `allowSystemInMessages`
- `stopWhenStepCount` (integer, default 1)
- `providerOptions` (nested map)
- `tools` (map of tool name to definition with `description`, `inputSchema` JSON schema, `mockResults` list, optional declarative `modelOutput`, and optional approval configuration)
- `providerTools`, `responseFormat`, `assertOutputValue`, `expectOutputValidationError`
- approval-resumption setup for scenarios replaying a second approval call
- `expectStreamError` (boolean, default false)

#### Scenario: Minimal config
- **WHEN** a config specifies only `model`
- **THEN** it is a valid single-step test case with no tools and no special provider options

#### Scenario: Tool call config
- **WHEN** a config specifies `tools` with `mockResults` and `stopWhenStepCount` > 1
- **THEN** the Go test SHALL register tools with `Execute` functions that return mock results from the list in order, one per tool execution

#### Scenario: Tool approval config
- **WHEN** a config specifies a tool with approval required
- **THEN** the Go runner and TypeScript tools SHALL configure that tool so approval is required before local execution

#### Scenario: Persisted UI tool output config
- **WHEN** a config supplies `uiMessages` containing a completed tool output
- **AND** the matching tool supplies a declarative `modelOutput`
- **THEN** the Go runner and TypeScript tools SHALL convert the UI messages with the configured tool set
- **AND** both paths SHALL use the configured model output in the provider request

#### Scenario: Approval resumption config
- **WHEN** a config specifies a prior tool call, approval request, and approval response
- **THEN** the Go runner and TypeScript tools SHALL seed equivalent model messages before replaying the provider fixture
- **AND** both SDKs SHALL use those messages to resolve the approval before the model call

#### Scenario: Configured provider-tool continuation history
- **WHEN** a config supplies `messages` containing prior assistant provider-tool calls and assistant/tool results with provider item metadata
- **THEN** the Go runner and TypeScript tools SHALL construct equivalent ordered model messages
- **AND** the captured request snapshot SHALL compare each SDK's provider-tool continuation items

#### Scenario: Provider options config
- **WHEN** a config specifies `providerOptions` with nested YAML map values
- **THEN** the Go test SHALL marshal each namespace value to JSON, wrap as `RawProviderOption`, and pass the resulting provider options to `StreamText`

#### Scenario: Configured file message part
- **WHEN** a config message contains a file part with `data: AAECAw==`, `mediaType: application/pdf`, and `filename: report.pdf`
- **THEN** the Go runner and TypeScript tools SHALL construct equivalent user file parts containing the same base64 data, media type, and filename
- **AND** generated request snapshots SHALL validate the provider-specific file request shape

#### Scenario: Provider inference
- **WHEN** a test case is located at `anthropic/upstream/tool-call/`
- **THEN** the Go test SHALL use the Anthropic provider without needing a `provider` field in `config.yaml`

#### Scenario: Expected stream error config
- **WHEN** a config sets `expectStreamError: true`
- **THEN** the Go runner SHALL require `StreamTextResult.Err()` to be non-nil while still comparing every emitted UI chunk against `expected.jsonl`

#### Scenario: Conflicting structured output expectations
- **WHEN** a config sets both `assertOutputValue: true` and `expectOutputValidationError: true`
- **THEN** the Go runner and the TypeScript tools SHALL reject the config

### Requirement: Configured message content shapes

Configured message content SHALL support scalar text or ordered `text`, `reasoning`, `file`, `tool-call` and `tool-result` parts with part `providerOptions`. File parts SHALL carry `mediaType`, optional `filename`, and base64 `data` or a provider `reference` map. Tool-call/result entries SHALL support tool ids, names, inputs or structured outputs, provider-executed state where applicable and per-part provider options.

#### Scenario: Configured message content shapes
- **WHEN** a configured assistant message contains ordered tool-call and tool-result parts
- **THEN** both loaders SHALL preserve ids, names, inputs/structured outputs, applicable provider-executed state and per-part provider options

### Requirement: Configured tool approval resumption

Both Go and TypeScript SHALL support conformance YAML tool approval for upstream-equivalent recorded flows, including tools always requiring approval. Approval-resumption setup SHALL allow seeding an assistant tool call plus approval request and a tool approval response, allowing approved and denied second-call fixtures to replay without manual code changes.

#### Scenario: Configured tool approval resumption
- **WHEN** a second-call fixture seeds a denied tool approval response
- **THEN** both paths SHALL seed the assistant call/request and tool response and replay the denied flow without manual code changes

### Requirement: Expected output format
Each streaming test case directory SHALL contain an `expected.jsonl` file with the expected UIMessageChunk sequence. The file SHALL contain one JSON object per line, each representing a single UIMessageChunk as produced by the upstream TypeScript SDK's `toUIMessageStream()`. For multi-step test cases, the file SHALL contain the full chunk sequence across all steps in a single file.

#### Scenario: Expected output is complete
- **WHEN** a multi-step test case produces chunks across 3 steps
- **THEN** `expected.jsonl` contains all chunks from all 3 steps in order, including `start-step`/`finish-step` boundaries

#### Scenario: Expected output uses deterministic IDs
- **WHEN** the TypeScript generator produces `expected.jsonl`
- **THEN** all SDK-generated IDs SHALL use a deterministic generator producing a sequential series (e.g., `id-0`, `id-1`, `id-2`)

### Requirement: Expected structured output format

A conformance test case MAY contain `expected-object.json` with the complete structured output produced by the upstream TypeScript SDK. The Go runner SHALL compare this value with the Go result. For legacy response-format-only fixtures that do not construct an SDK `Output`, the runner MAY reconstruct the comparison value from text-delta chunks. A fixture with `assertOutputValue: true` SHALL instead require the actual parsed `StreamTextResult.OutputValue()`.

#### Scenario: Parsed output matches upstream

- **WHEN** a test case sets `assertOutputValue: true`
- **THEN** the Go test SHALL require a non-null `expected-object.json` and compare its decoded value directly with `StreamTextResult.OutputValue()`
- **AND** the test SHALL fail if parsing fails or produces no value, without reconstructing it from text chunks
- **AND** regeneration SHALL fail and remove any stale object golden if upstream produces no parsed output

#### Scenario: Adapter output fails schema validation

- **WHEN** a test case sets `expectOutputValidationError: true`
- **THEN** the Go runner SHALL require a nil `StreamTextResult.OutputValue()` and a schema validation error from `StreamTextResult.OutputError()`
- **AND** the TypeScript generator SHALL omit or remove `expected-object.json` without claiming upstream schema validation
- **AND** the Go runner SHALL reject an object golden for the case and continue to compare the request and stream snapshots as usual

#### Scenario: Legacy response-format fixture has no OutputValue

- **WHEN** a test case contains `expected-object.json`, does not set `assertOutputValue`, and does not configure an SDK `Output`
- **THEN** the Go runner MAY reconstruct the actual comparison value from emitted text-delta chunks

#### Scenario: Upstream produces no structured output

- **WHEN** regeneration finds that the upstream SDK fails to produce the structured output for a test case
- **THEN** the generator SHALL remove any existing `expected-object.json` rather than keep a value upstream no longer produces

### Requirement: Expected request input format

Each provider-backed case SHALL contain `expected-requests.jsonl` capturing upstream TypeScript provider inputs: one JSON object per provider API request in request order. Each snapshot SHALL include HTTP method, normalized escaped target in `path`, normalized behavior-affecting headers and decoded JSON body. The target SHALL include any nonempty URL query with the escaped pathname.

#### Scenario: Single request fixture
- **WHEN** a test case performs one provider API request
- **THEN** `expected-requests.jsonl` contains exactly one request snapshot line

#### Scenario: Multi-step request fixture
- **WHEN** a test case performs multiple provider API requests
- **THEN** `expected-requests.jsonl` contains one request snapshot line per request in the same order as the requests occurred

#### Scenario: Request snapshot shape
- **WHEN** a request snapshot is parsed
- **THEN** it includes `method`, `path`, `headers`, and `body` fields
- **AND** `headers` is a JSON object of normalized header names to normalized values
- **AND** `body` is the decoded JSON request body as a JSON object
- **AND** `path` contains the escaped pathname followed by the nonempty query, if present, without scheme, authority or fragment

### Requirement: TypeScript recording tool

The system SHALL provide `test/conformance/tools/record.mts` to capture real API fixtures only in `recorded/`. It SHALL read `config.yaml`, proxy between upstream TypeScript SDK and the real API, run configured `streamText`, and save responses in the provider fixture format and UIMessageChunk output as `expected.jsonl` in the case directory.

#### Scenario: Recording a single-step test case
- **WHEN** the recording tool runs a config with `maxSteps: 1`
- **THEN** it captures one provider response as `input.sse` (SSE) or `input.chunks.txt` (Bedrock) and the UIMessageChunk sequence as `expected.jsonl`

#### Scenario: Recording a multi-step test case
- **WHEN** the recording tool runs a config with tools and `maxSteps` > 1
- **THEN** it captures each provider response in order as `input-1.sse`, `input-2.sse`, etc. (or `.chunks.txt` for Bedrock), and the full UIMessageChunk sequence as `expected.jsonl`

#### Scenario: Recording handles API errors
- **WHEN** a provider API call fails during recording (auth error, rate limit, network error)
- **THEN** the recording tool SHALL report the error with the test case name and continue to the next test case

#### Scenario: Selective recording
- **WHEN** the recording tool is invoked with a `--scenario <name>` flag
- **THEN** only the named test case is recorded

### Requirement: TypeScript generation tool
`test/conformance/tools/generate.mts` SHALL regenerate expectations from existing `upstream/` and `recorded/` fixtures without live API calls. For streaming cases it SHALL read `config.yaml` and the response fixture files, serve the input through a local test server, run the upstream TypeScript SDK pipeline, and write the resulting UIMessageChunk sequence to `expected.jsonl`.

#### Scenario: Regenerating expected output
- **WHEN** the generation tool runs for a streaming test case with existing fixtures
- **THEN** it produces `expected.jsonl` by piping the fixtures through the upstream TypeScript SDK with a deterministic ID generator

#### Scenario: Regenerating all test cases
- **WHEN** the generation tool is invoked without a `--scenario` flag
- **THEN** it regenerates `expected.jsonl` for streaming cases and `expected-generate.json` for supported unary cases

#### Scenario: Selective regeneration
- **WHEN** the generation tool is invoked with `--scenario <name>`
- **THEN** only matching test cases' expected outputs are regenerated

### Requirement: TypeScript request input capture
The TypeScript conformance generation and recording tools SHALL capture provider request inputs while producing fixture output. The generation tool SHALL capture requests sent to its replay server. The recording tool SHALL capture requests sent through its provider proxy and SHALL redact secrets before writing request snapshots.

#### Scenario: Generate request snapshots
- **WHEN** `test/conformance/tools/generate.mts` regenerates expected output for a test case
- **THEN** it writes `expected-requests.jsonl` from the upstream TypeScript provider requests observed during that run

#### Scenario: Record request snapshots
- **WHEN** `test/conformance/tools/record.mts` records a fixture from a real provider API
- **THEN** it writes `expected-requests.jsonl` from the upstream TypeScript provider requests observed during recording
- **AND** committed request snapshots do not contain API keys, bearer tokens, or other secret header values

### Requirement: Go replay server

The Go replay server in `test/conformance/runner.go` SHALL use `httptest.Server` to serve the fixture in the provider's transport format. For SSE streams, Go and TypeScript replay SHALL use `Content-Type: text/event-stream` and frame each legacy JSONL event as `event: <type>\ndata: <json>\n\n`, taking the event type from its JSON `type`.

#### Scenario: Single-step SSE replay
- **WHEN** the replay server receives a request for a single-step SSE streaming test case
- **THEN** it serves `input.sse` verbatim or `input.chunks.txt` with SSE framing, both as `text/event-stream`

#### Scenario: Multi-step replay
- **WHEN** the replay server receives sequential requests for a multi-step test case
- **THEN** it serves input 1 for the first request, input 2 for the second, etc.

#### Scenario: SSE framing
- **WHEN** the replay server serves a fixture line `{"type":"message_start",...}`
- **THEN** it sends `event: message_start\ndata: {"type":"message_start",...}\n\n` on the wire

#### Scenario: Fixtures exhausted
- **WHEN** the replay server receives more requests than available fixture files
- **THEN** it returns an HTTP error

### Requirement: Replay request sequencing

For multi-step cases, the replay server SHALL serve numbered fixtures in request order. It SHALL return an HTTP error when fixtures are exhausted.

#### Scenario: Replay request sequencing
- **WHEN** a third request arrives when a case contains only two numbered input files
- **THEN** the server SHALL return an HTTP error after serving those files in request order
- **AND** the runner SHALL reject the extra request attempt

### Requirement: Complete replay evidence

The Go runner SHALL validate the complete input layout for each discovered provider case and require one HTTP request attempt, one captured Go request, and one upstream request snapshot per input response. The provider-parts comparison is separate: an HTTP response may cause an error before a provider stream is returned.

#### Scenario: Valid input layout
- **WHEN** a case declares its replay operation
- **THEN** unary replay SHALL use only `input.response.json` and streaming replay SHALL use one unnumbered file or a contiguous sequence starting at 1, all using the same fixture format

#### Scenario: Unserved response
- **WHEN** replay uses only the first two responses of a three-input fixture
- **THEN** the runner SHALL identify the first unserved input and fail even if the requests and output so far match upstream

#### Scenario: Ambiguous or incomplete input layout
- **WHEN** a fixture mixes input layouts or leaves a gap in its numbered inputs
- **THEN** the runner SHALL reject the fixture before replay

#### Scenario: Incomplete or overlapping TypeScript replay requests
- **WHEN** a request arrives at an active TypeScript replay session
- **THEN** the session counts it before reading its body
- **AND** an overlapping request cannot consume a fixture response ahead of an unfinished body
- **AND** incomplete requests, requests outside the active session, replay errors, and unserved responses fail validation before direct generation writes goldens or the comparison accepts the result

### Requirement: Go conformance test runner

The system SHALL provide per-provider Go tests (e.g. `test/conformance/anthropic/conformance_test.go`) auto-discovering cases in provider `upstream/` and `recorded/`. For streaming cases the runner SHALL compare deterministic Go `StreamText` -> `ToUIMessageStream` output with `expected.jsonl`. Shared replay, comparison and helpers SHALL live in `test/conformance/runner.go`.

#### Scenario: Discovered provider case execution
- **WHEN** a provider test discovers a streaming test case directory
- **THEN** it SHALL parse `config.yaml`, infer provider from directories, start fixture replay, instantiate the provider pointing at replay, configure mock execute functions for defined tools, run `StreamText` -> `ToUIMessageStream` with a deterministic ID generator, collect chunks and compare them with `expected.jsonl`

#### Scenario: Conformance test passes for matching output
- **WHEN** the Go pipeline produces a UIMessageChunk sequence identical to `expected.jsonl`
- **THEN** the test passes

#### Scenario: Conformance test fails with diff
- **WHEN** the Go pipeline produces a UIMessageChunk sequence that differs from `expected.jsonl`
- **THEN** the test fails and reports a line-by-line diff showing which chunks differ

#### Scenario: Expected stream failure is compared
- **WHEN** a test case declares `expectStreamError: true`
- **THEN** the runner requires a non-nil result error
- **AND** it compares the emitted error-path UI chunks against `expected.jsonl` instead of failing solely because the result contains an error

#### Scenario: Auto-discovery across categories
- **WHEN** a new test case directory is added to either `upstream/` or `recorded/` under a provider
- **THEN** the Go test automatically discovers and runs it without any Go code changes

#### Scenario: Build tag gating
- **WHEN** Go tests run without the `conformance` build tag
- **THEN** conformance tests are not compiled or executed

### Requirement: Go request input comparison
The Go conformance runner SHALL capture actual Go provider requests during replay and compare them against `expected-requests.jsonl`. The runner SHALL fail when request counts differ, method or normalized escaped request target differs, normalized headers differ, or decoded JSON bodies differ. Comparison of the `path` field SHALL be exact, including query spelling and pair order; it SHALL NOT accept a query-bearing request as matching a legacy path-only expectation.

#### Scenario: Matching request input
- **WHEN** the Go provider sends the same request inputs as the upstream TypeScript provider
- **THEN** the conformance test passes the request input assertion

#### Scenario: Request count mismatch
- **WHEN** the Go provider sends fewer or more provider API requests than `expected-requests.jsonl` contains
- **THEN** the conformance test fails with a request count mismatch

#### Scenario: Request body mismatch
- **WHEN** the Go provider request body has a missing field, extra field, or different value compared with the expected request body
- **THEN** the conformance test fails and identifies the mismatched request index

#### Scenario: Request method or path mismatch
- **WHEN** the Go provider sends a different HTTP method or escaped request target than the expected snapshot
- **THEN** the conformance test fails and identifies the mismatched request index

#### Scenario: API version differs only in query
- **WHEN** the expected request target is `/v1/messages?api-version=2024-10-21&feature=a&feature=b` and the actual target differs only in the `api-version` value
- **THEN** the request comparison fails with a path mismatch and the request index

#### Scenario: Repeated values differ only in order
- **WHEN** otherwise identical expected and actual requests contain `feature=a&feature=b` and `feature=b&feature=a` respectively
- **THEN** the request comparison fails with a path mismatch and the request index

#### Scenario: Query is missing
- **WHEN** otherwise identical expected and actual requests differ only by presence of a nonempty query
- **THEN** the request comparison fails with a path mismatch and the request index

### Requirement: Order-insensitive JSON object comparison
Body comparison SHALL ignore JSON object field ordering and otherwise preserve fields, wire value types, array ordering and request sequence. Only declared provider request comparison rules may relax this equality.

#### Scenario: Same object fields in different order
- **WHEN** the expected and actual request bodies contain the same JSON object fields with the same values but in different serialized order
- **THEN** the request input assertion passes

#### Scenario: Ordered array differs
- **WHEN** the expected and actual request bodies differ only in the order of an application array, even one named `tools`
- **THEN** the request input assertion fails

#### Scenario: Tool declaration array differs only by order
- **WHEN** the expected and actual provider request envelopes contain the same tool declarations in different order
- **THEN** the request input assertion fails

#### Scenario: Multi-step request order differs
- **WHEN** the Go provider sends semantically matching requests in a different step order than the expected request snapshots
- **THEN** the request input assertion fails

### Requirement: Request header normalization
Request header comparison SHALL use provider-specific allowlists of behavior-affecting headers. Header names SHALL be normalized to lowercase, values SHALL be trimmed, secret values SHALL be redacted, and volatile transport headers SHALL be excluded from snapshots and comparisons.

#### Scenario: Header name casing differs
- **WHEN** the expected and actual requests use different casing for the same included header name
- **THEN** the request input assertion compares them as the same header

#### Scenario: Volatile header differs
- **WHEN** a volatile transport header such as `host`, `content-length`, `user-agent`, `accept-encoding`, or connection management differs
- **THEN** the request input assertion ignores that header

#### Scenario: Behavior-affecting header differs
- **WHEN** an included provider header such as a beta or version header differs
- **THEN** the request input assertion fails

#### Scenario: Beta header order differs
- **WHEN** expected and actual Anthropic beta headers contain the same comma-separated beta values in different order or with different whitespace
- **THEN** the request input assertion passes

#### Scenario: Secret header present
- **WHEN** an included auth header is present in a captured request
- **THEN** the snapshot records a redacted value rather than the secret header value
- **AND** the comparison verifies the normalized redacted representation

### Requirement: Provider-specific request value normalization
Provider-specific request value normalization SHALL be narrow and documented. For Anthropic, tool-result JSON content SHALL compare semantically whether it is serialized as a raw JSON string or as a single text content block containing JSON, and `web_search_result.page_age: null` SHALL compare the same as an omitted `page_age`.

#### Scenario: Anthropic tool result JSON serialization differs
- **WHEN** expected and actual Anthropic request bodies contain equivalent `tool_result` JSON content serialized with different JSON object field order or different raw-string versus text-block shape
- **THEN** the request input assertion passes

### Requirement: ID comparison strategy

The system SHALL compare UIMessageChunk IDs exactly. Provider content block IDs (e.g. stringified block index) and API tool call IDs are deterministic for a fixture. Message IDs SHALL use deterministic generators configured identically in Go and TypeScript. Sequences SHALL compare positionally except adjacent locally-executed tool output runs, whose completion order is normalized.

#### Scenario: Exact comparison with deterministic IDs
- **WHEN** both SDKs process the same fixture with deterministic message ID generators
- **THEN** the UIMessageChunk sequences are compared exactly (byte-identical JSON per line), except for the order within a run of adjacent locally-executed tool output chunks

#### Scenario: Concurrent tool outputs compare regardless of arrival order

- **WHEN** a step contains two locally-executed tools whose output chunks are adjacent in the expected sequence
- **AND** the Go implementation emits them in the opposite order because the second tool completed first
- **THEN** the comparison passes

#### Scenario: Success and error outputs normalize as one run

- **WHEN** a step contains one tool that succeeds and one that fails, and their `tool-output-available` and `tool-output-error` chunks are adjacent
- **THEN** the two chunks are compared as an unordered pair

#### Scenario: Provider-executed output order is still exact

- **WHEN** two adjacent `tool-output-available` chunks carry `providerExecuted: true` and are swapped relative to the fixture
- **THEN** the comparison fails

#### Scenario: Rejected tool call output order is still exact

- **WHEN** a rejected call's `tool-output-error` chunk is adjacent to an executed tool's output chunk and the two are swapped relative to the fixture
- **THEN** the comparison fails

### Requirement: Local tool output run normalization

In expected and actual sequences, the comparator SHALL sort each maximal adjacent run of `tool-output-available` and `tool-output-error` chunks by `toolCallId` before comparison, because local tools emit in completion order. A run SHALL NOT cross any other chunk type or step boundary; order relative to all other chunks SHALL stay exact.

#### Scenario: Local tool output run normalization
- **WHEN** adjacent local success and error outputs arrive in opposite completion order
- **THEN** the comparator SHALL sort the maximal run by `toolCallId` in both sequences without crossing other chunk types or step boundaries

### Requirement: Unavailable tool list normalization

In expected and actual sequences, the comparator SHALL sort the comma-separated tool names in an `errorText` of the form `AI_NoSuchToolError: Model tried to call unavailable tool '<name>'. Available tools: <names>.`, because upstream lists tools in object insertion order and Go ToolSet maps have none. Tool names, the remaining text and every other field SHALL stay exact.

#### Scenario: Unavailable tool list normalization
- **WHEN** upstream lists the available tools in declaration order and Go lists them by name
- **THEN** the comparison passes when the same names are listed
- **AND** a missing, extra or renamed tool still fails the comparison

### Requirement: Rejected and provider-executed output ordering

An output whose `toolCallId` has a `tool-input-error` in the sequence is a rejected call emitted during model-stream reading; it SHALL be excluded from and end local-output runs. A chunk with `providerExecuted: true` SHALL also be excluded from and end runs: provider-executed outputs SHALL retain exact recorded provider order.

#### Scenario: Rejected and provider-executed output ordering
- **WHEN** a provider-executed output separates two local outputs
- **THEN** it SHALL end the normalization run and stay exactly ordered; the local outputs SHALL NOT be regrouped across it

### Requirement: Recorded tool approval conformance fixtures

The conformance suite SHALL include recorded fixtures for Anthropic tool approval flows that compare Go `StreamText` -> `ToUIMessageStream` output against upstream TypeScript SDK output. The recorded coverage SHALL include a pending approval request, an approved local tool execution resumed from an approval response, and a denied local tool execution resumed from an approval response.

#### Scenario: Recorded approval request fixture
- **WHEN** `mise run test-conformance` runs the recorded approval request fixture
- **THEN** the Go UI chunk sequence SHALL exactly match the upstream TypeScript `expected.jsonl`
- **AND** the sequence SHALL include a `tool-approval-request` chunk for the tool call

#### Scenario: Recorded approved execution fixture
- **WHEN** `mise run test-conformance` runs the recorded approved execution fixture
- **THEN** the Go UI chunk sequence SHALL exactly match the upstream TypeScript `expected.jsonl`
- **AND** the sequence SHALL show the approved tool execution result before the subsequent model response completes

#### Scenario: Recorded denied execution fixture
- **WHEN** `mise run test-conformance` runs the recorded denied execution fixture
- **THEN** the Go UI chunk sequence SHALL exactly match the upstream TypeScript `expected.jsonl`
- **AND** the sequence SHALL preserve the denied approval response and execution-denied behavior expected by upstream

#### Scenario: Conformance expected output is regenerated from local upstream beta
- **WHEN** approval conformance fixtures are added or refreshed
- **THEN** their `expected.jsonl` files SHALL be generated with `test/conformance/tools/generate.mts` using the local upstream TypeScript SDK clone/dependencies

### Requirement: Bedrock provider conformance directory

The conformance harness SHALL host Bedrock fixtures under `test/conformance/bedrock/` with the same `upstream/` and `recorded/` category split used for other providers. Each test case SHALL contain `config.yaml`, one or more `input*.chunks.txt` fixture files, and an `expected.jsonl` of UIMessageChunk output produced by the upstream TypeScript `@ai-sdk/amazon-bedrock` SDK.

#### Scenario: Bedrock upstream fixtures imported

- **WHEN** upstream Bedrock fixtures from `@ai-sdk/amazon-bedrock/src/__fixtures__/` are imported
- **THEN** they are placed under `test/conformance/bedrock/upstream/<name>/` with one fixture per test case directory and a corresponding `config.yaml`

#### Scenario: Bedrock upstream INDEX

- **WHEN** Bedrock upstream fixtures exist
- **THEN** `test/conformance/bedrock/upstream/INDEX.yaml` maps each upstream fixture filename (without extension) to its imported test case directory or `null` if not yet imported

#### Scenario: Bedrock recorded fixtures

- **WHEN** a fixture is captured via `record.mts` against a real Bedrock endpoint
- **THEN** it is placed under `test/conformance/bedrock/recorded/<name>/` with a `config.yaml` including a `prompt` field for re-recording

### Requirement: AWS event-stream replay framing

The replay server SHALL support a Bedrock framing mode that serves fixture lines as AWS Smithy event-stream binary frames instead of SSE. Each fixture line MUST be encoded as a single frame with a `:event-type` header set to the outer JSON key of the line and a payload equal to the inner JSON object. The HTTP response Content-Type MUST be `application/vnd.amazon.eventstream`.

#### Scenario: Bedrock replay encodes binary frames

- **WHEN** the replay server is in Bedrock mode and a fixture line is `{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}`
- **THEN** the wire response contains a Smithy event-stream frame with `:event-type=contentBlockDelta` and JSON payload `{"contentBlockIndex":0,"delta":{"text":"hi"}}`

#### Scenario: Bedrock replay content type

- **WHEN** the replay server is in Bedrock mode
- **THEN** the HTTP response carries `Content-Type: application/vnd.amazon.eventstream`

#### Scenario: Multi-step Bedrock replay

- **WHEN** the replay server is in Bedrock mode for a multi-step case with `input-1.chunks.txt` and `input-2.chunks.txt`
- **THEN** sequential requests receive the corresponding fixture as separate event-stream binary responses

#### Scenario: Malformed Bedrock fixture fails before replay

- **WHEN** a Bedrock streaming fixture contains an invalid, truncated, oversized, or unrepresentable fixture line
- **THEN** the replay reader SHALL report the fixture path and line before serving any response for the case, without skipping or repairing the input
- **AND** Go replay SHALL reject lines exceeding its JSON decoder's nesting limit; the TypeScript reader and recorder do not duplicate that limit

#### Scenario: Anthropic replay unaffected

- **WHEN** the replay server is in Anthropic SSE mode
- **THEN** the SSE wire format and Content-Type are unchanged from the existing behavior

### Requirement: Bedrock conformance Go test runner

The system SHALL provide `test/conformance/bedrock/conformance_test.go` that discovers test cases under `test/conformance/bedrock/{upstream,recorded}/`, instantiates `bedrock.New(modelID, bedrock.WithBaseURL(replay.BaseURL))`, and, for streaming cases, runs `StreamText` -> `ToUIMessageStream` with a deterministic ID generator and compares the resulting UIMessageChunk sequence against `expected.jsonl`.

#### Scenario: Bedrock conformance pass

- **WHEN** the Go Bedrock pipeline produces a UIMessageChunk sequence identical to the recorded `expected.jsonl`
- **THEN** the test passes

#### Scenario: Bedrock conformance fails with diff

- **WHEN** the Go Bedrock pipeline diverges from `expected.jsonl`
- **THEN** the test fails with a line-by-line diff showing which chunks differ

#### Scenario: Auto-discovery for Bedrock

- **WHEN** a new test case directory is added under `test/conformance/bedrock/upstream/` or `test/conformance/bedrock/recorded/`
- **THEN** the Go Bedrock test discovers and runs it without any Go code changes

#### Scenario: Build tag gating

- **WHEN** Go tests run without the `conformance` build tag
- **THEN** the Bedrock conformance test is not compiled or executed

### Requirement: TypeScript recording and generation support Bedrock

The TypeScript tools (`record.mts`, `generate.mts`) SHALL operate on Bedrock fixture directories. `record.mts` SHALL capture fixtures from real Bedrock APIs into `test/conformance/bedrock/recorded/`. `generate.mts` SHALL pipe fixtures from `test/conformance/bedrock/{upstream,recorded}/` through the upstream `@ai-sdk/amazon-bedrock` SDK to regenerate the expected output for each fixture's operation.

#### Scenario: Record against Bedrock

- **WHEN** the recorder runs with `--provider bedrock --scenario simple-text`
- **THEN** it captures the raw event-stream JSON chunks as `input.chunks.txt` and the UIMessageChunk output as `expected.jsonl` under `test/conformance/bedrock/recorded/simple-text/`

#### Scenario: Invalid or unrepresentable Bedrock capture

- **WHEN** a Bedrock response includes a malformed or truncated binary frame, a bad CRC, or a frame that cannot be represented by the event-only JSONL format
- **THEN** the recorder SHALL report the scenario, response step and frame location, and SHALL NOT replace any recording files for the case
- **AND** it SHALL validate lines with the TypeScript replay reader before replacing recording files, preserving valid payload text except for insignificant line-break whitespace needed to fit JSONL

#### Scenario: Generate Bedrock expected output

- **WHEN** the generator runs with `--scenario bedrock/`
- **THEN** it regenerates `expected.jsonl` for streaming cases and `expected-generate.json` for unary cases under `test/conformance/bedrock/{upstream,recorded}/` using the registered `@ai-sdk/amazon-bedrock` SDK

### Requirement: Bedrock recorded coverage of core paths

The recorded Bedrock fixtures SHALL cover at minimum: simple text generation, single tool call, parallel tool calls, and reasoning/thinking. Each fixture's `expected.jsonl` MUST be byte-identical to the upstream TypeScript SDK output for the same configuration.

#### Scenario: Simple text recorded fixture

- **WHEN** `mise run test-conformance` runs the `bedrock/recorded/simple-text` case
- **THEN** the Go UIMessageChunk sequence exactly matches the upstream TypeScript `expected.jsonl`

#### Scenario: Tool call recorded fixture

- **WHEN** `mise run test-conformance` runs the `bedrock/recorded/tool-call` case
- **THEN** the Go UIMessageChunk sequence exactly matches the upstream TypeScript `expected.jsonl` and includes a tool call chunk

#### Scenario: Recorded ConverseStream tool result continuation

- **WHEN** the replay runs a recorded two-step scenario in which ConverseStream first returns a function tool call and the SDK executes the fixture's deterministic tool
- **THEN** the replay compares both requests, including the matching assistant `toolUse` and user `toolResult` with the same tool use ID in the second request
- **AND** provider stream parts and UI chunks are compared against the pinned upstream, covering the tool input, UI tool output, and final text response

#### Scenario: Parallel tool calls recorded fixture

- **WHEN** `mise run test-conformance` runs the `bedrock/recorded/parallel-tool-calls` case
- **THEN** the Go UIMessageChunk sequence exactly matches the upstream TypeScript `expected.jsonl` and contains two concurrent tool calls in the same step

#### Scenario: Thinking text recorded fixture

- **WHEN** `mise run test-conformance` runs the `bedrock/recorded/thinking-text` case
- **THEN** the Go UIMessageChunk sequence exactly matches the upstream TypeScript `expected.jsonl` and contains reasoning content parts

#### Scenario: Guardrail provider options request fixture

- **WHEN** `mise run test-conformance` runs the `bedrock/recorded/guardrail` case
- **THEN** the Go request matches the upstream `expected-requests.jsonl`
- **AND** the top-level `guardrailConfig` preserves the configured identifier, version, trace, and stream processing mode fields

### Requirement: Conformance baseline consistency

The conformance tooling SHALL use the registered upstream parity baseline as the declared source of truth for TypeScript package versions used to generate expected outputs and request snapshots. A validation check SHALL compare the baseline manifest against the conformance tools dependency pins and fail when the declared versions differ.

#### Scenario: Conformance dependencies match baseline

- **WHEN** the conformance TypeScript dependency pins match the upstream parity baseline manifest
- **THEN** baseline validation passes

#### Scenario: Conformance dependencies drift from baseline

- **WHEN** a conformance TypeScript dependency pin differs from the upstream parity baseline manifest
- **THEN** baseline validation fails and identifies the mismatched dependency

### Requirement: Snapshot generation declares upstream baseline

The TypeScript conformance generation and recording workflow SHALL be traceable to the registered upstream parity baseline. Regenerating `expected.jsonl` and `expected-requests.jsonl` SHALL use the package versions declared by the baseline, and upgrade workflows SHALL update the baseline metadata alongside regenerated snapshots.

#### Scenario: Expected output is regenerated

- **WHEN** a contributor regenerates conformance expected outputs and request snapshots
- **THEN** the generated artifacts are produced using TypeScript package versions that match the registered upstream parity baseline

#### Scenario: Baseline upgrade regenerates snapshots

- **WHEN** a contributor bumps upstream TypeScript package versions for a parity upgrade
- **THEN** regenerated expected outputs and request snapshots are reviewed together with the baseline manifest update

### Requirement: Parity check runs conformance signal

The repository parity check command SHALL run the conformance test signal required by the upstream parity baseline. The command MAY run the full conformance suite or a documented stable subset, but the selected scope SHALL be recorded so contributors know which conformance coverage was enforced.

#### Scenario: Full conformance is configured

- **WHEN** the upstream parity baseline requires full conformance
- **THEN** the parity check command runs the full conformance test suite

#### Scenario: Stable subset is configured

- **WHEN** the upstream parity baseline requires only a stable conformance subset
- **THEN** the parity check command runs that subset and documents that full conformance remains advisory

### Requirement: Truncated provider stream coverage

The conformance suite SHALL include deterministic fixtures for provider streams that close without a finish part. Coverage SHALL distinguish an incomplete stream with no model output from an incomplete stream with partial model output and SHALL compare direct provider replay against the registered upstream UI chunk sequence.

#### Scenario: Empty truncated provider stream

- **WHEN** a provider response emits only administrative metadata and closes without a finish part
- **THEN** upstream expected output contains an error chunk and no finish chunk
- **AND** the Go result reports a stream error

#### Scenario: Partial truncated provider stream

- **WHEN** a provider response emits model output and closes without a finish part
- **THEN** upstream expected output retains the partial chunks, emits `finish-step`, and finishes with reason `other`
- **AND** the Go result does not report a stream error

### Requirement: Conformance as confidence suite

The conformance suite SHALL be treated as both an upstream parity checker and an executable confidence suite for provider-boundary and UI-boundary behavior. When reported bugs or new features can be represented through recorded provider chunks, provider request snapshots, or structured output snapshots, contributors SHOULD add or update conformance coverage before or alongside implementation changes.

#### Scenario: Bug is reproducible through replay

- **WHEN** a reported bug can be expressed as provider fixture input and expected upstream output
- **THEN** the conformance fixture is added or updated before the implementation fix is considered complete

#### Scenario: Provider behavior changes

- **WHEN** provider request conversion, response parsing, provider-defined tools, or provider options change
- **THEN** the conformance evidence includes request snapshots, stream output snapshots, or a documented reason existing coverage is sufficient

#### Scenario: Core stream behavior changes

- **WHEN** core orchestration, stream part conversion, UI chunk output, tools, or structured output behavior changes
- **THEN** the conformance evidence includes UI chunk snapshots, structured output snapshots, or a documented reason existing coverage is sufficient

### Requirement: Provider-independent core UI conformance

The suite SHALL support deterministic provider-independent core orchestration/UI lifecycle cases unsuitable for timed provider replay, under `test/conformance/ui/<capability>/<scenario>/`. Each SHALL contain `expected.jsonl` traced to the registered baseline and run actual Go `StreamText` -> `ToUIMessageStream` with a controlled mock model. They SHALL NOT require `config.yaml`, provider chunks or `expected-requests.jsonl`; provider discovery/inventory SHALL exclude them.

#### Scenario: Generated-file UI chunk parity

- **WHEN** a controlled model replays a `data:` URL-valued reasoning-file and inline-data file stream parts
- **THEN** Go SHALL emit the same resolved `reasoning-file` and `file` UI chunks, fields, metadata, ordering, and lifecycle chunks as the registered upstream `ai` package
- **AND** the expected sequence SHALL be reproducible from the fixture's stream-part input and exact-baseline TypeScript generator without external network access

#### Scenario: Cancellation before the first step part

- **WHEN** context cancellation occurs after `stream-start` and before any subsequent provider part is processed
- **THEN** the UI sequence SHALL consist of `start` and a single `abort` chunk containing the cancellation reason
- **AND** the UI finish callback SHALL report `IsAborted` as true

#### Scenario: Cancellation after partial output

- **WHEN** text start and partial text delta parts are emitted before context cancellation
- **THEN** the UI sequence SHALL preserve those emitted text chunks in order and end with exactly one `abort` chunk
- **AND** the UI finish callback SHALL report `IsAborted` as true

#### Scenario: Provider output is pending when cancellation is observed

- **WHEN** the provider's first step parts are queued but cancellation is observable before orchestration processes them
- **THEN** neither the pending provider parts nor `start-step` SHALL appear in the UI sequence
- **AND** the UI sequence SHALL consist of `start` and a single `abort` chunk

#### Scenario: Reproduce cancellation fixture expectations

- **WHEN** the cancellation scenarios are run with a controlled mock model in the registered TypeScript `ai` package
- **THEN** the Go UI sequence SHALL match the generated expectations
- **AND** the fixtures SHALL document how to regenerate them without contacting a provider API

#### Scenario: Core UI cases remain outside provider fixture inventory

- **WHEN** parity coverage inventory scans conformance cases
- **THEN** provider-independent core UI cases without `config.yaml` SHALL NOT be treated as incomplete provider fixtures

### Requirement: OpenAI conformance provider directory

The suite SHALL include `test/conformance/openai/` with `upstream/`, `recorded/` and conformance-build-tagged `conformance_test.go` auto-discovering cases through the shared runner. Tests SHALL instantiate OpenAI Responses pointed at replay via a base-URL request option with a deterministic ID generator, compare the output against the golden for the fixture's operation and captured requests with `expected-requests.jsonl`.

#### Scenario: OpenAI case auto-discovery
- **WHEN** a new test case directory is added under `test/conformance/openai/upstream/` or `test/conformance/openai/recorded/`
- **THEN** the OpenAI conformance test discovers and runs it without Go code changes

#### Scenario: OpenAI conformance passes for matching output
- **WHEN** the Go OpenAI provider produces output matching `expected.jsonl` for streaming or `expected-generate.json` for unary, and requests matching `expected-requests.jsonl`
- **THEN** the OpenAI conformance test passes

#### Scenario: Build tag gating for OpenAI cases
- **WHEN** Go tests run without the `conformance` build tag
- **THEN** the OpenAI conformance tests are not compiled or executed

### Requirement: OpenAI request header normalization
The conformance runner SHALL define an OpenAI request-header allowlist of
behavior-affecting headers, normalizing header names to lowercase, trimming
values, redacting the OpenAI authorization secret, and excluding volatile
transport headers from snapshots and comparisons.

#### Scenario: OpenAI auth header redacted
- **WHEN** an OpenAI request carries an `Authorization` header
- **THEN** the snapshot records a redacted value rather than the secret
- **AND** the comparison verifies the normalized redacted representation

#### Scenario: OpenAI behavior-affecting header differs
- **WHEN** an included OpenAI header such as a beta or version header differs between expected and actual requests
- **THEN** the request input assertion fails

### Requirement: OpenAI request value normalization
OpenAI request-body normalization SHALL preserve the order of the `input` item
array and treat object field ordering as insensitive, consistent with the
order-insensitive JSON object comparison requirement. Any OpenAI-specific
semantic equivalences SHALL be narrow and documented.

#### Scenario: OpenAI input array order is significant
- **WHEN** expected and actual OpenAI request bodies contain an `input` array with the same items in different order
- **THEN** the request input assertion fails

#### Scenario: OpenAI object field order is ignored
- **WHEN** expected and actual OpenAI request bodies contain the same object fields with the same values in different serialized order
- **THEN** the request input assertion passes

### Requirement: OpenAI TypeScript tooling support
The TypeScript recording and generation tools SHALL support the OpenAI provider:
`createModel` SHALL construct an `@ai-sdk/openai` Responses model, the recording
tool SHALL define the OpenAI base URL and require `OPENAI_API_KEY`, and the
generation tool SHALL regenerate `expected.jsonl` for streaming cases or
`expected-generate.json` for unary cases, plus `expected-requests.jsonl`, from
committed inputs without API keys.

#### Scenario: Generate OpenAI goldens offline
- **WHEN** `mise run generate-conformance` runs against committed OpenAI fixtures
- **THEN** the request and operation-specific output goldens are regenerated without any API key

#### Scenario: Record OpenAI fixtures requires key
- **WHEN** the recording tool runs an OpenAI scenario without `OPENAI_API_KEY`
- **THEN** the tool reports the missing key and does not record

### Requirement: OpenAI conformance fixture coverage

OpenAI fixtures SHALL cover at least simple text, function calls, reasoning summaries, JSON-schema output, provider-executed built-ins (e.g. web search) with citations, `previous_response_id` continuation, and provider-tool continuation taxonomy for shell, local-shell, tool-search, apply-patch and custom tools. `upstream/INDEX.yaml` SHALL map upstream Vercel fixture names to local directories.

#### Scenario: Text generation fixture
- **WHEN** `mise run test-conformance` runs the OpenAI simple-text fixture
- **THEN** the Go UIMessageChunk sequence exactly matches the upstream TypeScript `expected.jsonl`

#### Scenario: Provider-executed tool fixture
- **WHEN** `mise run test-conformance` runs the OpenAI web-search fixture
- **THEN** the Go output includes the provider-executed tool-call, tool-result, and source chunks matching upstream

#### Scenario: Provider-tool continuation fixtures
- **WHEN** `mise run test-conformance` runs the OpenAI provider-tool continuation fixtures
- **THEN** the Go requests preserve upstream item-reference, native call/output taxonomy, tool-name mapping, and call/result ids
- **AND** the requests exactly match the registered upstream TypeScript snapshots

### Requirement: Parity coverage inventory

The repository SHALL provide a parity coverage inventory command that validates local conformance fixture completeness and provider upstream fixture index coverage. For Anthropic, Bedrock, OpenAI, and OpenAI-compatible, it SHALL use the exact Git release tag of each provider package version registered in `test/conformance/upstream.yaml`, not the repository-wide `upstream.commit`. Before checking fixtures, it SHALL verify the package name and version in the manifest at the resolved tag.

#### Scenario: Fixture artifacts are complete

- **WHEN** a conformance test case has a `config.yaml`
- **THEN** the inventory verifies the test case has `expected-requests.jsonl` and the expected output file for its operation (`expected-generate.json` for generation, `expected.jsonl` for streaming)

#### Scenario: Provider packages have different release commits

- **WHEN** the registered provider releases point to different commits
- **THEN** each provider `INDEX.yaml` covers the fixtures at its own release commit
- **AND** each index entry refers to a source at that commit, and each imported input is byte-identical to its source
- **AND** local Git replacement refs do not affect the source lookup

#### Scenario: Provider release source cannot be verified

- **WHEN** the exact release tag is missing or its package manifest is unavailable or does not match the registered name and version
- **THEN** the inventory fails with a diagnostic identifying the release, without falling back to the repository-wide revision

#### Scenario: Upstream fixture is not imported

- **WHEN** a fixture exists at the registered provider release but is not imported
- **THEN** an unimported unary fixture is indexed as `null`, but an unimported streaming fixture fails the inventory check

### Requirement: Expanded conformance configuration

The conformance harness SHALL support parity-sensitive `streamText`, `convertToModelMessages`, and `toUIMessageStream` options needed to reproduce upstream behavior. The supported config SHALL include configured `messages` with text, reasoning, base64 file, and provider-reference file parts; `toolChoice`; `activeTools`; `streamOptions`; persisted `uiMessages`; declarative tool `modelOutput`; tool `providerOptions`; and tool error simulation.

#### Scenario: Provider-reference file message is configured

- **WHEN** a fixture config declares a file message part with `mediaType`, optional `filename`, and a provider `reference` map
- **THEN** the Go conformance path SHALL build a provider file part with canonical reference data
- **AND** the TypeScript path SHALL build the equivalent tagged reference file part

#### Scenario: Provider-reference request is snapshotted

- **WHEN** an OpenAI fixture supplies a provider-reference file message
- **THEN** `expected-requests.jsonl` SHALL assert the resolved provider file ID in the outgoing request

#### Scenario: Tool choice is configured

- **WHEN** a fixture config declares `toolChoice`
- **THEN** the Go and TypeScript conformance paths pass the same tool choice to the SDK

#### Scenario: Active tools are configured

- **WHEN** a fixture config declares `activeTools`
- **THEN** the Go and TypeScript conformance paths pass the same active tool filter to the SDK

#### Scenario: UI stream options are configured

- **WHEN** a fixture config declares `streamOptions`
- **THEN** the Go and TypeScript conformance paths apply equivalent UI message stream options

#### Scenario: Tool execution error is configured

- **WHEN** a function tool config declares a mock error
- **THEN** the Go and TypeScript conformance paths make the tool execution fail with the configured message

#### Scenario: Persisted UI messages are configured

- **WHEN** a fixture config declares `uiMessages`
- **THEN** the Go and TypeScript conformance paths convert those messages with the configured tools before invoking `streamText`

#### Scenario: Tool model output is configured

- **WHEN** a function tool config declares `modelOutput`
- **THEN** the Go and TypeScript conformance paths expose equivalent `ToModelOutput` behavior for persisted successful tool results

### Requirement: Escaped request target normalization

TypeScript and Go capture SHALL use escaped pathname plus nonempty query, omitting scheme, authority, fragment and empty query marker; empty pathname SHALL become `/`. They SHALL preserve query order, repeated keys/values, percent escaping, literal plus, key-only parameters and empty values without decoding, re-encoding, sorting or collapsing pairs. Queryless escaped paths SHALL remain unchanged.

#### Scenario: Behavior-affecting query and repeated values
- **WHEN** either implementation captures `/v1/messages?api-version=2024-10-21&feature=a&feature=b`
- **THEN** `path` is `/v1/messages?api-version=2024-10-21&feature=a&feature=b`

#### Scenario: Escaped path and query delimiters
- **WHEN** either implementation captures `/v1/a%2Fb?q=a%26b%3Dc&space=a+b&space=a%20b`
- **THEN** `path` is `/v1/a%2Fb?q=a%26b%3Dc&space=a+b&space=a%20b`
- **AND** no escaped delimiter is interpreted as a path separator or query pair separator

#### Scenario: Interleaved duplicates and empty values
- **WHEN** either implementation captures `/v1/messages?feature=a&flag&feature=b&empty=&feature=a`
- **THEN** `path` preserves that complete target without regrouping, deduplicating or adding an equals sign to `flag`

#### Scenario: Percent-encoded UTF-8 and escape spelling
- **WHEN** either implementation captures `/v1/%E2%9C%93?q=%e2%9c%93`
- **THEN** `path` retains `/v1/%E2%9C%93?q=%e2%9c%93` without changing escape spelling

#### Scenario: Queryless request
- **WHEN** either implementation captures `/v1/messages`
- **THEN** `path` remains `/v1/messages`

#### Scenario: Empty query marker
- **WHEN** either implementation captures `/v1/messages?`
- **THEN** `path` is `/v1/messages`

#### Scenario: Absolute URL with empty path and fragment
- **WHEN** either implementation captures `https://example.test?x=1#ignored`
- **THEN** `path` is `/?x=1`

#### Scenario: Literal apostrophe in a serialized query
- **WHEN** either implementation captures `/v1/messages?q=O'Reilly` or `https://example.test/v1/messages?q=O'Reilly`
- **THEN** `path` is `/v1/messages?q=O'Reilly`, not `/v1/messages?q=O%27Reilly`

#### Scenario: Query delimiter appears only in a fragment
- **WHEN** either implementation captures `/v1/messages#ignored?not=a-query`
- **THEN** `path` is `/v1/messages`, without the fragment's apparent query

### Requirement: Cross-language request target regression evidence

The harness SHALL maintain shared synthetic request cases and committed TypeScript-generated `expected-requests.jsonl` in `test/conformance/testdata/request-snapshots/`, outside provider inputs. At least one snapshot SHALL include nonsecret behavior-affecting API-version query and ordered repeated values. Evidence SHALL be identified as harness-only sensitivity testing, not recorded provider behavior or new provider support.

#### Scenario: Matching cross-language snapshot
- **WHEN** Go captures the requests represented by the shared synthetic cases
- **THEN** the production comparator accepts them against the committed TypeScript-generated request snapshots
- **AND** both implementations' target assertions retain the API version and repeated values

#### Scenario: Stale TypeScript expectation
- **WHEN** recomputing snapshots from the shared cases differs from the committed JSONL
- **THEN** the normal TypeScript test/check fails without changing the committed file

#### Scenario: Executable mismatch witness
- **WHEN** a focused test captures a request differing only in API version, repeated-value order or query presence from the committed TypeScript expectation
- **THEN** the production comparator reports a path mismatch and fails its isolated test invocation
- **AND** the enclosing regression test verifies that rejection without failing the normal suite

#### Scenario: Explicit harness regeneration
- **WHEN** a contributor explicitly regenerates the harness request expectations
- **THEN** the registered conformance tools' request snapshot normalizer and JSONL writer produce the expectations from controlled nonsecret cases
- **AND** no provider response inputs, upstream pins or fixture provenance are modified

### Requirement: TypeScript request-target regression checks

TypeScript tests SHALL assert independently declared target values and verify committed expectations are current without rewriting them during normal tests.

#### Scenario: TypeScript request-target regression checks
- **WHEN** recomputed shared-case request snapshots differ from committed JSONL
- **THEN** the TypeScript test SHALL fail without rewriting the expectation

### Requirement: Go production request-target regression checks

Go tests SHALL load shared TypeScript expectations through the production loader, capture corresponding requests through the production snapshot function and exercise the production comparator for matching and mismatching queries.

#### Scenario: Go production request-target regression checks
- **WHEN** a Go test changes only API version in a captured shared request
- **THEN** the production loader, capture and comparator path SHALL reject the mismatch against the TypeScript expectation

### Requirement: Fixture configuration rejects unknown keys

TypeScript generation/recording and Go replay SHALL reject keys undeclared by any config type at top level and every structured nested value. Errors SHALL name the key and location and stop generation, recording or replay before snapshots are produced or consumed. Payloads SHALL remain open. A shared fixture listing every key at every level SHALL be accepted by both loaders to enforce key alignment.

#### Scenario: Nested configuration key boundaries
- **WHEN** unknown keys occur in structured config values or arbitrary payload maps
- **THEN** unknown-key rejection SHALL cover `tools.<name>`, `providerTools.<name>`, message entries/content parts, model-output items, approvals, stream options, tool choice and response format. Payload keys SHALL remain arbitrary in provider options, JSON schemas, tool inputs/outputs, provider tool arguments, headers and UI message parts

#### Scenario: Misspelled top-level key

- **WHEN** a fixture sets `stopWhenStepCoun: 2`
- **THEN** both loaders reject it and name `stopWhenStepCoun`

#### Scenario: Misspelled key in a message part

- **WHEN** a configured tool-call content part sets `toolCallID` instead of `toolCallId`
- **THEN** both loaders reject it and name `toolCallID`, including the Go path that decodes message content in a custom unmarshaler

#### Scenario: Payload maps stay open

- **WHEN** a fixture puts arbitrary keys inside `providerOptions`, a tool `inputSchema`, a tool-call `input` or a UI message part
- **THEN** both loaders accept it

#### Scenario: Key sets stay aligned

- **WHEN** one loader declares a key the shared all-keys fixture does not contain, or the other loader rejects a key the fixture contains
- **THEN** that language's alignment test fails

### Requirement: Provider-parts golden

Every streaming case of an enabled provider SHALL contain `expected-provider-parts.jsonl`: the parts the registered upstream model emitted for each model call, raw chunks included, one entry per call in emission order. The Go runner SHALL compare normalized provider parts of each call against it.

#### Scenario: Finish count per message stop
- **WHEN** the unchanged `programmatic-tool-calling` upstream fixture is replayed
- **THEN** the golden SHALL contain one finish part per `message_stop` and the Go parts SHALL match it, including part count and order

#### Scenario: Raw ordering
- **WHEN** a case enables raw chunks
- **THEN** the golden SHALL record raw parts in the order upstream emits them relative to the parts their frames produce, and Go SHALL match that order

#### Scenario: Narrow normalization
- **WHEN** Go and upstream parts are compared
- **THEN** only these SHALL be normalized: generated source and MCP tool-call IDs; the Go-only `provider`, `responseHeaders` and `usage` fields on `response-metadata`; the response timestamp for providers that derive it from the HTTP `Date` header; absent versus false `isError`; and the content of errors that carry no provider status

#### Scenario: Provider errors are compared in full
- **WHEN** an error part carries a status code
- **THEN** its message, status code and retryability SHALL be compared with upstream's

#### Scenario: Every enabled provider is green
- **WHEN** the conformance suite runs
- **THEN** every streaming case of every enabled provider SHALL match its golden without an allowlist entry, or the case SHALL appear on the allowlist with a tracking issue

#### Scenario: Multi-step case
- **WHEN** a case replays `input-1.chunks.txt` and `input-2.chunks.txt` as two model calls
- **THEN** the golden SHALL contain two call entries and Go SHALL match each in order

#### Scenario: Unrelated difference is visible
- **WHEN** a case differs from upstream for a reason outside the change under test
- **THEN** it SHALL be listed on an explicit allowlist naming a tracking issue, and SHALL NOT be skipped silently

### Requirement: Provider-parts golden scope

Anthropic, Bedrock, OpenAI and OpenAI-compatible SHALL be enabled. Fixture inputs SHALL remain unmodified, and non-streaming operations SHALL NOT have a provider-parts golden because they produce no stream parts.

#### Scenario: Generate operation
- **WHEN** a Bedrock case uses the non-streaming generate operation
- **THEN** it SHALL have no `expected-provider-parts.jsonl` and the runner SHALL NOT require one

### Requirement: Synthetic provider unary cases

Unary behavior that no recorded or upstream fixture exhibits MAY be covered by labeled synthetic responses under `test/conformance/testdata/`. Expected results SHALL be generated by running the registered upstream `doGenerate`, and the Go result SHALL match the upstream content, finish reason, usage and provider metadata, or both SHALL fail the call.

#### Scenario: Input transformations
- **WHEN** a synthetic response carries input transformations, an empty array, null, nothing, or a malformed entry
- **THEN** Go SHALL match the upstream-generated result, or fail the call where upstream does

### Requirement: Synthetic provider stream cases

Scenarios that no recorded or upstream fixture exhibits MAY be covered by synthetic provider stream inputs under `test/conformance/testdata/`, never under `<provider>/recorded/` or `<provider>/upstream/`. Each input SHALL be labeled synthetic, and its expected parts SHALL be generated by running the registered upstream package. They SHALL NOT be presented as recorded or upstream evidence.

#### Scenario: Multiple deltas in one message
- **WHEN** a synthetic Anthropic stream has three `message_delta` events before one `message_stop`
- **THEN** the upstream-generated expectation and the Go parts SHALL both contain exactly one finish

#### Scenario: Error and incomplete-stream shapes
- **WHEN** synthetic streams contain an error between delta and stop, an error without stop, an error as first frame, or end after a delta
- **THEN** Go provider parts SHALL match the upstream-generated expectation for each

#### Scenario: Expectations are regenerated on baseline upgrade
- **WHEN** the generation workflow runs against a new registered baseline
- **THEN** synthetic case expectations SHALL be regenerated from the upstream packages declared by that baseline

### Requirement: Full gateway provider conformance matrix

The conformance harness SHALL discover the entire existing provider fixture corpus and create a gateway execution row for each fixture with both the registered upstream `@ai-sdk/gateway` client and the Go `providers/grafana` client. The default run SHALL NOT filter cases by supported providers or capabilities, skip unsupported cases, or convert incompatibilities into expected passes. Provider-independent `ui/` mock-model cases SHALL remain in the direct suite and outside the gateway provider inventory.

#### Scenario: Full inventory
- **WHEN** the default gateway suite discovers N provider fixtures
- **THEN** its report contains exactly 2N uniquely identified fixture/client rows
- **AND** every discovered provider and both fixture categories are represented

#### Scenario: A new fixture or provider appears
- **WHEN** a provider fixture is added to the existing corpus
- **THEN** both client rows are included automatically
- **AND** missing execution wiring produces a harness setup failure rather than silent omission

#### Scenario: Local selective execution
- **WHEN** a contributor selects a scenario or client for reproduction
- **THEN** the report identifies the selected scope
- **AND** the filtered result is not represented as a full matrix result

### Requirement: Gateway execution preserves scenario semantics

Gateway streaming scenarios SHALL execute the calling SDK's high-level text streaming and UI conversion pipeline using the fixture's existing inputs and options. Local tools and multi-step orchestration SHALL remain in the calling SDK. Existing unary fixtures SHALL execute the corresponding client model generation operation. The harness SHALL NOT strip options, bypass high-level defaults, substitute another backend protocol, or alter scenario behavior to accommodate gateway limitations.

#### Scenario: High-level default is rejected
- **WHEN** upstream text streaming sends an automatic tool choice and the gateway rejects it
- **THEN** the TypeScript gateway row fails with the rejection evidence
- **AND** the harness does not remove the tool choice or replace the call with low-level streaming

#### Scenario: Multi-step tool execution
- **WHEN** a fixture configures local tool results and multiple model steps
- **THEN** each calling SDK executes its configured tool loop
- **AND** successive gateway backend requests consume the fixture's recorded responses in order

#### Scenario: Unary fixture
- **WHEN** a fixture declares the existing generate operation
- **THEN** both gateway client rows exercise generation rather than substituting streaming
- **AND** applicable unary and request expectations are checked

### Requirement: Gateway replay runs the plugin package in one Grafana stack

Gateway conformance SHALL target the candidate plugin package loaded by one Grafana instance at the pinned plugin end-to-end image and reached at the Grafana App Platform route with a service account token. Plugin settings SHALL use the plugin's Grafana settings section and the repository's development feature toggles. The harness SHALL disable plugin preinstallation and update checks and SHALL NOT import the gateway implementation into reusable SDK or conformance modules.

#### Scenario: Offline plugin execution
- **WHEN** gateway conformance runs without provider credentials
- **THEN** clients call the plugin route through Grafana and the plugin calls only configured replay backends for model operations
- **AND** production provider conversion and ProviderWire handling execute without fabricated provider input files

#### Scenario: Plugin uses the same-revision package
- **WHEN** the harness runs without an explicit plugin directory
- **THEN** it builds the plugin package from the checkout for only the Linux architecture of the selected Grafana image
- **AND** the report records the package source revision and the backend's module inventory

#### Scenario: One stack serves every row
- **WHEN** the full matrix runs
- **THEN** a single Grafana stack serves all admitted rows after at most one boot per rejected provider type
- **AND** the catalog has one provider instance and replay listener per provider type and configured lane, and one public model per provider, lane and backend model

#### Scenario: Catalog mirrors the direct provider setup
- **WHEN** the harness generates the gateway catalog
- **THEN** each provider instance enables the provider settings the direct baseline uses to construct that provider, such as structured outputs for the OpenAI-compatible provider
- **AND** each public model admits exactly the union of Anthropic server-side fallback models and container skills that its fixtures request, and nothing else

### Requirement: Independent bounded gateway attempts

The harness SHALL isolate replay counters, request capture and tool state by distributing each client’s rows round-robin across lanes and binding each listener to its one active fixture. It SHALL bound startup, readiness, execution and teardown, and SHALL NOT terminate unrelated rows on provider setup or scenario failure.

#### Scenario: Concurrent packaged replay
- **WHEN** the full packaged matrix runs with `N` lanes
- **THEN** up to `N` rows SHALL execute concurrently, but a lane SHALL start its next row only after its current row has settled
- **AND** different lanes SHALL retain independent provider destinations and preserve native TLS and Bedrock SigV4 validation
- **AND** results SHALL reconcile against the full fixture/client inventory in its original order

#### Scenario: Reuse isolated replay control
- **WHEN** the runner starts, activates, deactivates or finishes provider replay
- **THEN** it SHALL use authenticated HTTP over reusable host-loopback connections to the sidecar
- **AND** control operations SHALL require a credential unique to the run without publishing a container port or changing the isolated network

#### Scenario: Missing backend support
- **WHEN** the plugin exits at startup with an explicit unsupported-type reason for a configured provider instance
- **THEN** every row of that provider fails at provider setup with the logged reason recorded
- **AND** the report states that client invocation did not occur
- **AND** the stack boots again without that provider so other provider scenarios continue

#### Scenario: Startup cause is not explicit
- **WHEN** Grafana exits before readiness without an explicit provider-configuration rejection
- **THEN** the run fails as an unclassified harness startup failure and every row is reported as not executed
- **AND** the report retains container state, bounded logs and the attempted catalog
- **AND** it does not infer provider incompatibility from an opaque process failure

#### Scenario: Stack stops during the run
- **WHEN** Grafana or the plugin stops responding after a failed row
- **THEN** remaining rows are reported as not executed due to the stopped stack

#### Scenario: Separate client replay state
- **WHEN** both clients run the same multi-step fixture
- **THEN** each starts with the first provider response and fresh tool results
- **AND** requests from one attempt cannot consume another attempt's responses

#### Scenario: Request outside its row
- **WHEN** a replay server receives a request after its row finished or before the next row starts
- **THEN** the request is refused without consuming a fixture response
- **AND** the run fails with a harness error naming the provider and the previous row, if there was one

#### Scenario: Scenario timeout
- **WHEN** a client or stream exceeds its execution deadline
- **THEN** that row fails with its stage and available evidence
- **AND** owned resources are cleaned up and subsequent attempts continue

#### Scenario: Release owned resources
- **WHEN** the run succeeds, fails, expires or is canceled, including after an ambiguous container creation failure
- **THEN** the harness SHALL release the containers, listeners, processes and staging files it owns

### Requirement: Shared upstream conformance oracle

Both gateway clients SHALL be checked against the existing direct upstream expectations for UI chunks, backend provider requests, provider stream parts observed at the client model boundary, and applicable structured-output, usage, and unary artifacts. Gateway replay SHALL NOT write fixture inputs or expectations. Comparisons SHALL preserve the established direct conformance normalization rules and SHALL NOT introduce gateway-specific suppression to obtain passing results. Agreement between the two gateway clients alone SHALL NOT establish conformance. Intentional gateway differences SHALL remain reported discrepancies unless a separate reviewed contract change defines an equivalence.

#### Scenario: Provider request differs despite matching text
- **WHEN** emitted UI chunks match but the gateway changes a behavior-affecting backend request field
- **THEN** the row fails with a request diff identifying the request and field

#### Scenario: Both clients share a defect
- **WHEN** both gateway clients produce the same output but it differs from the direct upstream expectation
- **THEN** both rows fail against that expectation

#### Scenario: Early rejection prevents backend requests
- **WHEN** a gateway call fails before reaching the replay server
- **THEN** the report retains the call error and missing expected backend requests
- **AND** assertions that could not execute are not reported as passing

#### Scenario: Registered gateway execution overview
- **WHEN** a gateway unary result or streamed finish part carries the plugin's top-level `providerMetadata.gateway.execution` overview
- **THEN** the gateway lane removes that key and the `gateway.routing` summary the plugin publishes with it before comparing the unary artifact or provider parts, under the equivalence registered in `upstream.yaml`
- **AND** a `gateway.routing` value without an execution overview remains compared
- **AND** other gateway keys, native provider metadata, content, and other parts remain compared exactly, and the direct suite applies no such removal

#### Scenario: Existing normalization remains valid
- **WHEN** outputs differ only in an already permitted direct conformance equivalence, such as adjacent locally executed tool output order
- **THEN** both gateway client comparisons apply the same existing equivalence
- **AND** unrelated chunk ordering and fields remain significant

### Requirement: Gateway adapter mapping replay

Each committed provider-parts stream SHALL be consumed through the Gateway's Chat Completions, Anthropic Messages, OpenAI Responses and ProviderWire adapters without contacting a provider. The comparison SHALL use the provider parts as input and each client API's contract as the oracle, not snapshots of Gateway output. It SHALL cover text, client functions, terminal outcomes, represented usage and reasoning, and distinguish documented projection limits from unexpected differences.

#### Scenario: A supported provider stream crosses the adapter boundary

- **WHEN** a committed stream carries text, client function calls, usage, or reasoning
- **THEN** each official Chat Completions, Messages and Responses Go SDK SHALL consume the applicable stream and observe the values and terminal outcome specified for that API
- **AND** ProviderWire SHALL preserve the contracted stream parts and independently preserve the represented client request fields in the model call

#### Scenario: The target API cannot represent a provider part

- **WHEN** a stream carries a provider-only feature outside an adapter's supported subset
- **THEN** the adapter SHALL apply its documented projection or safe failure rather than returning that feature as an unrelated client operation

### Requirement: Complete gateway failure reporting

The gateway suite SHALL produce a machine-readable report and human-readable summary with stable fixture/client identities, execution stages, outcomes, assertion diffs, and diagnostic artifact references. It SHALL reconcile results with the discovered inventory and distinguish compatibility failures, provider setup failures, and harness/infrastructure failures. It SHALL exit nonzero for any failing or unexecuted row, missing or duplicate result, empty default inventory, or infrastructure failure. Diagnostics SHALL redact credentials and bound captured logs.

#### Scenario: Multiple independent failures
- **WHEN** several scenarios fail for different reasons
- **THEN** the suite attempts all independently runnable rows without fail-fast
- **AND** reports totals and per-provider/per-client results with available diffs
- **AND** replay, comparator, and log diagnostics SHALL be retained without replacing an earlier primary row failure stage

#### Scenario: Global infrastructure failure
- **WHEN** stack startup infrastructure or the runner fails before all rows can execute
- **THEN** the report identifies the infrastructure failure and affected unexecuted rows
- **AND** the command exits nonzero without claiming provider compatibility results for those rows

#### Scenario: Missing result
- **WHEN** a discovered fixture/client pair has no result record
- **THEN** inventory reconciliation fails the run as incomplete

### Requirement: Shared selected Gateway row execution

A Gateway conformance runner SHALL accept selected rows without selecting them again. It SHALL preserve each row's identity and attribute client execution only to the spawn of the row's SDK driver. It SHALL reconcile the results with the selection and retain the primary failure stage and available diagnostics.

#### Scenario: Setup or comparison runs without an SDK client

- **WHEN** a row is skipped, rejected, or cannot start its client
- **THEN** its result does not count a client invocation and cannot pass
- **AND** later independently runnable rows continue

#### Scenario: Row or aggregate evidence cannot be saved

- **WHEN** a row's evidence write fails
- **THEN** the result records the failure without referencing unavailable evidence
- **AND** when aggregate reporting fails, the run cannot report completion successfully

### Requirement: Required gateway conformance for merging

The repository SHALL provide `mise run test-conformance-gateway` and an independent gateway CI job that runs the full two-client provider matrix. The existing required `conformance-test` status SHALL succeed only when both direct conformance and gateway conformance succeed. The direct conformance job SHALL run independently and retain its own failing status. Gateway conformance SHALL NOT be a prerequisite of plugin package validation or retention. The gateway job SHALL use the same pinned Grafana image as the plugin end-to-end tests. CI SHALL publish available summaries and diagnostics after failures.

#### Scenario: Direct conformance passes and gateway conformance fails
- **WHEN** the required direct suite passes and gateway rows fail
- **THEN** the gateway check is visibly unsuccessful with its report available
- **AND** the required `conformance-test` status fails, blocking merging but not independently blocking plugin package validation

#### Scenario: Gateway failure is not disguised
- **WHEN** the gateway suite exits nonzero
- **THEN** final CI status preserves that failure after diagnostic collection
- **AND** expected-failure annotations, ignored exit codes, and continue-on-error do not convert the check to success

#### Scenario: Direct regression remains blocking
- **WHEN** an existing direct conformance scenario regresses
- **THEN** the existing required check fails regardless of the gateway result

### Requirement: Unary provider-result golden

For Anthropic, Bedrock, OpenAI Responses and OpenAI-compatible Chat Completions, unary replay SHALL serve unchanged `input.response.json` as `application/json`. The registered `doGenerate` SHALL produce `expected-generate.json` offline. Go `DoGenerate` SHALL match ordered content, finish reason, usage, all provider metadata namespaces and warnings. The runner SHALL compare the single captured request with `expected-requests.jsonl`.

#### Scenario: Unary result matches upstream
- **WHEN** a unary fixture replays successfully
- **THEN** the Go provider result matches the upstream golden, including both metadata namespaces when the provider emits both
- **AND** the single captured provider request matches the pinned request snapshot

#### Scenario: Unary input is missing
- **WHEN** a unary fixture has no `input.response.json`
- **THEN** replay fails instead of falling back to stream input

#### Scenario: Unary golden is missing or unreadable
- **WHEN** replay discovers a unary fixture without a readable result golden
- **THEN** the test fails before calling the provider and identifies the expected file and regeneration command instead of skipping the fixture

#### Scenario: Unary golden differs from the result
- **WHEN** the fixture's golden is invalid or differs from the Go provider result
- **THEN** the test fails even if the request snapshot matches

#### Scenario: Unary request differs from its snapshot
- **WHEN** the actual provider request differs from the snapshot or the request count is not one
- **THEN** the test fails even if the result matches

#### Scenario: Unary behavior is not representable
- **WHEN** the registered upstream adapter returns a structured-output text selection not represented by the golden projection
- **THEN** generation fails and identifies the unsupported result field

#### Scenario: Live recorder refuses unary cases
- **WHEN** the recorder is pointed at a fixture with `operation: generate`
- **THEN** it rejects the operation without making a live request

### Requirement: Complete request JSON
The harness SHALL decode exactly one JSON value from each nonempty request body and each saved snapshot line.

#### Scenario: Trailing content is not a request
- **WHEN** otherwise valid JSON is followed by non-whitespace bytes or a second JSON value in the request body or snapshot line
- **THEN** decoding fails

### Requirement: Provider request comparison rules
Tool results SHALL retain their wire shapes in captured and stored snapshots. Comparison MAY relax equality only for the two specified Anthropic Messages fields on POST requests. It SHALL NOT parse JSON encoded inside strings.

#### Scenario: Missing hosted web search result age
- **WHEN** the only difference is null versus absent `page_age` inside an Anthropic Messages assistant hosted web search result
- **THEN** the request input assertion passes

#### Scenario: Tool result shape or metadata differs
- **WHEN** a tool-result string is replaced by a JSON value or a text block loses metadata
- **THEN** the request input assertion fails

#### Scenario: Bare Anthropic text block and shorthand
- **WHEN** an Anthropic Messages user `tool_result` has either a scalar string or exactly one block with only `type: text` and the identical `text`
- **THEN** the request input assertion passes without changing either stored representation

#### Scenario: JSON-looking text is opaque
- **WHEN** a tool-result string changes even if the old and new strings encode the same JSON object
- **THEN** the request input assertion fails

### Requirement: Offline Vertex Gateway replay

The Gateway conformance checks SHALL also replay the shared Claude on Vertex
differential inputs through the mounted operator Vertex route. This check SHALL
cover both public Gateway clients and report separately from the discovered
provider matrix. It SHALL NOT use live credentials or imply Vertex recording
provenance.

#### Scenario: Unary and streaming Vertex fixture replay
- **WHEN** each Gateway client sends the unary and streaming scenarios
- **THEN** the offline replay asserts the service-account exchange, bearer authentication, and native operation target and request body
- **AND** both client results match the pinned direct SDK for structured tool output, ordered stream parts, finish reason, and usage

### Requirement: Offline Claude on Vertex differential

Required conformance tests SHALL run the public Go and pinned TypeScript Claude on Vertex constructors with no network inference or external credentials. The outbound capture SHALL preserve the SDKs' actual route construction and compare the HTTP method, regional origin, escaped path, query, auth mode without credential values, and complete JSON request. A reused Anthropic Messages response SHALL be identified as shared protocol input, not as a Vertex recording or proof of live acceptance.

#### Scenario: Unary and streaming managed requests
- **WHEN** each SDK replays unary and streaming Anthropic Messages input through its Vertex constructor
- **THEN** the differential verifies the distinct predict actions, the model in the path and not the body, Vertex version, messages and stream fields
- **AND** it compares meaningful unary output, ordered stream parts, finish reason and final usage

#### Scenario: Negative controls
- **WHEN** the captured target falls back to direct Anthropic or selects the wrong predict action, or one replay loses a stream delta or final usage
- **THEN** the same comparisons reject the corresponding route or output mismatch

### Requirement: Verbatim SSE recording

New HTTP SSE recordings SHALL save the original response body in `input.sse` or contiguous `input-N.sse` files. Go and TypeScript SHALL replay these bytes verbatim as `text/event-stream`. Legacy JSONL fixtures and Bedrock storage remain unchanged.

#### Scenario: Recording eligibility

- **WHEN** an identity SSE HTTP response completes, no SDK step fails or is interrupted, and the body ends with an LF-terminated blank line
- **AND** when `assertOutputValue` is enabled, the pinned SDK produces a non-null parsed output
- **THEN** the recorder stores the response bytes without rewriting event names, data, or delimiters
- **ELSE** the recorder reports failure without replacing existing fixtures

### Requirement: Recorded mounted inbound API conformance

Matching-dialect inbound conformance SHALL retain an authentic acquisition
separately from expectations generated by replay through a pinned official
SDK. The mounted lane SHALL compare observed SDK behavior and native HTTP
independently, without modifying fixture inputs or expectations.

#### Scenario: Record official Chat text

- **WHEN** a contributor explicitly records a fresh unary or streaming Chat text or structured result
- **THEN** the official Node SDK sends the declared bounded request to the authorized backend through the shared recorder
- **AND** the recorder stages the original unary JSON or ordered stream data, redacted observed native request, SDK outcome and provenance together
- **AND** invalid or incomplete acquisition does not publish evidence

#### Scenario: Prepare live recording without credentials

- **WHEN** the live recording command starts
- **THEN** it uses the installed pinned runtime and dependencies without an install step
- **AND** missing prerequisites fail before provider I/O and identify the credential-free setup command

#### Scenario: Record tool continuations

- **WHEN** the declared Chat acquisition includes streamed tool exchanges
- **THEN** each tool turn must pass validation before the next native request may be sent
- **AND** the next request uses observed tool names, arguments and call IDs and actual deterministic local results
- **AND** reordered results and receipt-dependent calls preserve their observed associations
- **AND** each actual native request is checked before forwarding and every response and SDK outcome is captured in order

#### Scenario: Generate independently

- **WHEN** the generator reads the original input without live credentials
- **THEN** the pinned official SDK calls replay directly and the generated projection agrees with the acquired SDK outcome
- **AND** continuations are driven from actual SDK tool calls, not prebuilt request history or expected results
- **AND** the expectation binds the capture and request to the SDK pin and input digests
- **AND** acquisition files are not modified

#### Scenario: Compare mounted replay

- **WHEN** both official Chat clients run the recorded case through the mounted platform test host
- **THEN** the harness compares SDK outcome and the actual translated native request against the independent expectation
- **AND** it checks the native credential by role before redaction
- **AND** a missing, stale, incomplete, extra or uninvoked required witness fails the selected run
- **AND** a filtered run does not claim full Gateway or live-provider evidence

#### Scenario: Select an independent lane

- **WHEN** a contributor selects a lane or one canonical row
- **THEN** only the named lane's inventory is discovered
- **AND** those selected rows are executed and reconciled in the same report
- **AND** selectors that do not name a lane or row still require the full inventory

#### Scenario: Independent checks

- **WHEN** mounted evidence is available
- **THEN** direct and required ProviderWire parity and legacy Chat tests remain independent

### Requirement: Required recorded Chat replay

The Gateway CI worker SHALL verify the independent direct SDK expectations for the recorded Chat and Messages profiles and run one complete offline mounted inbound replay on the candidate checkout. Its result SHALL contribute to required conformance without replacing the direct, ProviderWire, or standalone Chat checks.

#### Scenario: Required source candidates

- **WHEN** CI validates a source pull request, a merge group, or a push to the default branch
- **THEN** it checks every discovered recorded Chat and Messages expectation and runs the full mounted inbound lane once without external provider credentials
- **AND** missing or stale expectations, failed replay, or an absent report prevent required conformance from passing
- **AND** a filtered run does not satisfy the required check

#### Scenario: Narrative-only exemption

- **WHEN** the classifier confirms a narrative-only pull request
- **THEN** CI skips recorded inbound work
- **AND** failed or unknown classification does not bypass required replay

### Requirement: Official recorded Messages profiles

The inbound harness SHALL audit recorded Messages cases independently of Chat.
Acquisition SHALL use the pinned official SDK on the explicit compatibility
API version. Missing, stale or partial evidence SHALL fail verification.

#### Scenario: Text and history

- **WHEN** a declared Messages request uses string content or explicit text blocks
- **THEN** acquisition and direct replay SHALL preserve the declared shape and ordered history
- **AND** mounted native comparison SHALL report equivalent string-to-block conversion or coalescing of contiguous plain-text turns of the same role without accepting any changed text, order or metadata

#### Scenario: Native tool negotiation

- **WHEN** an applicable Messages case declares client function tools on a model that requires a beta header in the native provider profile
- **THEN** the official SDK SHALL send that header explicitly and the recorder SHALL verify and preserve the observed value
- **AND** mounted replay SHALL compare the header and the tool declarations without deleting either from the evidence
- **AND** a text-only case SHALL NOT send the tool beta

#### Scenario: Unary and streamed tool responses

- **WHEN** a declared case includes a unary request or numbered streamed client-tool exchanges
- **THEN** the recorder SHALL retain the complete native JSON entity or each ordered response respectively
- **AND** each continuation SHALL use actual SDK-observed assistant calls and IDs with their validated fixture-owned local results
- **AND** every materialized request SHALL be guarded before outbound I/O, including appended tool results

#### Scenario: Separate acquisition and proof

- **WHEN** a profile has no complete live acquisition or a case fails replay
- **THEN** the harness SHALL report the missing or mismatched evidence and SHALL NOT call an offline control a live or mounted pass

### Requirement: Portable isolated Gateway replay

Gateway conformance SHALL use the same fixture and comparison workflow on native Linux Docker and macOS Docker Desktop. Grafana and replay SHALL share a run-owned internal Docker network. No test container SHALL publish a port or receive a Docker control socket. Host access to Grafana SHALL be loopback-only. The test SHALL NOT require live provider credentials or send model requests to live providers.

#### Scenario: Same offline command across Docker hosts
- **WHEN** either host runs ordinary and signed Bedrock streaming fixtures
- **THEN** both public clients use the same fixture inputs and direct expectations
- **AND** Bedrock replay still validates the regional scoped signature and dummy session credentials over verified TLS

#### Scenario: Standalone and combined selection
- **WHEN** either Gateway command selects ProviderWire rows
- **THEN** it passes the selected rows to the same packaged Grafana runtime and honors the same platform selection
- **AND** the combined command keeps inbound replay and its race-enabled test host independent

### Requirement: Gateway matrix attributes the mounted backend

Reports SHALL identify the actual Grafana image digest and Linux platform, corresponding mounted plugin executable and digest, plugin source revision and backend module inventory, client versions, registered upstream baseline, and every stack boot.

#### Scenario: Image platform differs from the host
- **WHEN** the selected Grafana image architecture differs from the orchestrating host architecture
- **THEN** the harness identifies and validates the packaged Linux backend for the selected image architecture
- **AND** it fails before client invocation if the corresponding backend is missing or mismatched

### Requirement: Gateway row phase timing

Packaged ProviderWire and recorded inbound conformance SHALL record phase durations as additive monotonic milliseconds in their existing row evidence. Timing SHALL NOT affect invocation, outcomes, comparisons, teardown, report summaries, or public evidence.

#### Scenario: Packaged replay row
- **WHEN** a packaged row reaches replay activation, SDK child execution, replay deactivation, comparison, or Docker log collection
- **THEN** its evidence records each observed duration separately
- **AND** SDK child duration covers observed process spawn through command settlement, not SDK CPU time

#### Scenario: Parallel Gateway conformance preparation
- **WHEN** the existing Gateway conformance job runs
- **THEN** the conformance package and inbound race binaries SHALL build concurrently with bounded compiler concurrency
- **AND** timing-sensitive checks SHALL run after the compilation barrier, while all existing checks remain required
- **AND** the job SHALL record phase durations separately without changing the release package build

#### Scenario: Failure diagnostics
- **WHEN** a packaged run completes or a row fails after invoking its client
- **THEN** the harness SHALL collect bounded container logs once for the run and separately for each failed invoked row, without collecting row-specific logs for clean passes

#### Scenario: Recorded inbound row
- **WHEN** an inbound row closes a ready host, tears down replay, or compares evidence
- **THEN** its evidence records each of these operations that ran separately
- **AND** cleanup internal to a failed host startup is not reported as a separate teardown
- **AND** if any SDK children spawned, their elapsed times are summed within the existing client workflow duration, not added to it

#### Scenario: Partial execution
- **WHEN** a row fails or is canceled
- **THEN** the existing row evidence retains the phase durations added by this requirement for operations that ran and settled, including failed operations
- **AND** a skipped phase or child that never spawned has no duration, rather than an inferred zero

### Requirement: Offline Gateway compatibility evidence preview

The repository SHALL provide an opt-in preview that projects one existing recorded inbound or standalone ProviderWire conformance report to versioned JSON and Markdown. The preview SHALL identify its scope and describe execution evidence, not product support.

#### Scenario: Project a scoped attempt

- **WHEN** a contributor previews one Gateway report
- **THEN** the preview shows recognized row identities, client pins where evidenced, row outcomes, invocation and matching evidence counts
- **AND** it distinguishes an uninvoked selected row from a failed comparison or a combination outside the inventory
- **AND** it does not infer a refusal or capability from outcomes or diagnostics

#### Scenario: Do not overstate a run

- **WHEN** selection is filtered, evidence is partial, a row was not invoked, the tested checkout was dirty, or source, pin or provenance cannot be verified
- **THEN** the preview does not claim a complete pass and makes the limitation visible
- **AND** caller-supplied CI metadata is separate from report facts and binds only the supplied attempt

#### Scenario: Match passing row evidence

- **WHEN** the preview checks a passing row
- **THEN** its native request count matches the fixture replay inputs
- **AND** an inbound row has one captured SDK exchange and one successful native credential-role check per request, with an affirmative aggregate credential result
- **AND** a standalone ProviderWire row's replay route identifies the same row and provider
- **AND** missing or contradictory evidence prevents a complete pass without changing the recorded outcome of the row

#### Scenario: Safe preview data

- **WHEN** the source evidence contains logs, payloads, arbitrary labels or unsafe paths
- **THEN** the preview does not include those values
- **AND** a local row evidence link is emitted only for a matching safe sibling artifact
- **AND** previewing the report does not contact CI or change any existing gate or publication behavior

### Requirement: Recorded Responses replay

The conformance runner SHALL support explicitly selected current official Go and Node SDK replay of genuine native Responses events through the authenticated public Gateway namespace route. It SHALL report independently observed direct and mounted SDK evidence and native requests without modifying existing recordings or changing the default ProviderWire and inbound inventories. Normal candidate-source CI SHALL separately require the registered offline Responses inventory.

#### Scenario: Observe a supported mounted stream

- **WHEN** a recorded text, stateless tool continuation, or structured output row is selected
- **THEN** the runner SHALL check native method, path, request body, and credential separation
- **AND** it SHALL independently check SDK-observed interim deltas, ordered item/content lifecycle, identity correlation, terminal status, and usage
- **AND** a tool continuation SHALL use the preceding SDK-observed call and verify the corresponding native tool result

#### Scenario: Reject before native execution

- **WHEN** the runner probes the public route without authentication, with an authenticated non-POST method, or with disallowed storage
- **THEN** it SHALL confirm the corresponding 401, 405, or 400 refusal and no native request

#### Scenario: Require the registered Responses inventory on candidate source

- **WHEN** CI tests a pull request, a main push, or a merge-group candidate, except a pull request positively classified as documentation-only
- **THEN** required conformance CI SHALL separately run the registered recorded Responses inventory through a race-built platform test host and plugin with scoped loopback TLS trust
- **AND** it SHALL require the exact nonempty set of unique registered row IDs, successful direct and mounted SDK invocations, valid corresponding native requests, and zero native calls for the refusals
- **AND** it SHALL publish sanitized evidence attributable to the tested candidate, run and attempt, including row IDs, fixture digests, and per-leg evidence
- **AND** it SHALL NOT change the separately required packaged ProviderWire or recorded inbound Chat and Messages checks or give their plugin builds the Responses test trust

#### Scenario: Selected evidence cannot be skipped

- **WHEN** a selected row does not run, cannot consume or match the expected native inputs, or the run, evidence validation, publication, or cleanup fails
- **THEN** the required Responses check SHALL NOT pass
- **AND** when execution can publish diagnostics, they SHALL be bounded and shall not include raw SDK, native, or process output

### Requirement: Recorded Responses successful stream breadth

The mounted Responses replay SHALL compare direct and mounted successful streams with both pinned official SDKs for distinct supported families in the legacy tape set. It SHALL preserve the original inputs and existing selected text, single-tool and strict-object cases.

#### Scenario: Sibling calls and dependent turns

- **WHEN** a recording contains multiple calls in one turn or a chain of dependent calls
- **THEN** the comparison SHALL check each item's ordered lifecycle and argument fragments with their item and call identities
- **AND** each SDK-observed call SHALL receive its corresponding recorded application result in the correct continuation
- **AND** the replay SHALL check the actual request issued by each SDK, then verify each native request against its separately recorded history and backend credential role

#### Scenario: Reasoning and structured outputs

- **WHEN** a recording contains reasoning together with text or tool items, or returns a distinct declared structured format
- **THEN** the comparison SHALL check reasoning summaries, item order, text and completed usage, accounting for the codec's omission of encrypted reasoning and its omission of reasoning items from the native continuation
- **AND** structured text SHALL satisfy the recorded native format, including array and choice wrappers and schema-less JSON objects
- **AND** saved evidence SHALL redact opaque encrypted reasoning without relaxing the runtime request comparison

#### Scenario: Missing or misassociated stream evidence

- **WHEN** a comparison has a lost or reordered fragment, or a continuation binds an output to the wrong recorded call
- **THEN** the comparison SHALL fail even if a terminal answer is present.

### Requirement: Mounted Responses failure and interruption evidence
Credential-free Gateway conformance SHALL test the mounted namespace `POST /v1/responses` route through the registered official OpenAI Go and Node clients. It SHALL distinguish the HTTP response, wire events and SDK interpretation. The required Responses invocation SHALL reuse its tagged build for an isolated terminal test host and require separate terminal evidence, without changing the recorded-success inventory.

#### Scenario: An imported early error is not a mounted failed event
- **WHEN** the registered upstream quota tape is replayed directly and through the mounted route
- **THEN** direct wire evidence SHALL retain the native failure sequence, with SDK errors reported separately
- **AND** the Gateway SHALL respond with a redacted HTTP rate-limit error before starting SSE

#### Scenario: An active stream fails
- **WHEN** a synthetic backend fails after emitting output with a live caller
- **THEN** the mounted stream SHALL emit exactly one redacted `response.failed` after that output and SHALL NOT report completion or an incomplete result
- **AND** a control that omits the native failure SHALL NOT produce the explicit native error's mapped category

#### Scenario: Transport interrupts the stream
- **WHEN** a transport is truncated, a mounted caller aborts after receiving output, or the test host route deadline expires during a mounted response
- **THEN** the test SHALL distinguish that interruption from a provider terminal
- **AND** canceled or expired mounted streams SHALL NOT synthesize a terminal event or retry the provider request

#### Scenario: Incomplete outcomes
- **WHEN** a synthetic backend reports a length or content-filter finish
- **THEN** the mounted clients and wire SHALL observe exactly one incomplete terminal with the correct reason, output and usage
- **AND** an explicit replay of the length-limited native acquisition SHALL require its validated original SSE and provenance; missing evidence SHALL fail, not pass or skip
