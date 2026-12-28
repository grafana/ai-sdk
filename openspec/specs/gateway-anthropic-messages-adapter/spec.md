# gateway-anthropic-messages-adapter Specification

## Purpose
Define the Anthropic Messages request subset, response and SSE mapping, the
catalog model list that Anthropic clients use for discovery, error documents and
client evidence over the shared Gateway runtime and host contract.
The platform owns authentication, and the runtime owns selection, execution and
stream lifecycle. The adapter applies selected Anthropic settings, including
per-tool input streaming preferences.

## Requirements

### Requirement: Messages route on the plugin route table

The Gateway SHALL serve the Anthropic Messages API as `POST v1/messages` under
`namespaces/{namespace}/` and `namespaces/{namespace}/modelcatalogs/{name}/`.
The namespace route SHALL use the `anthropic_messages` telemetry label and the
catalog route SHALL use `catalog_anthropic_messages`. Both SHALL use an
Anthropic host-error writer. The catalog route SHALL use the shared parent
catalog validation and catalog access decision, and declare `get` access on
`ModelCatalog/messages`, granted by `aigateway:modelinvoker`. A
client SHALL address it by using `/apis/<group>/<version>/namespaces/<namespace>`
as the Anthropic base URL. Any query string, including `?beta=true`, and the
`anthropic-version` and `anthropic-beta` headers SHALL be accepted and SHALL NOT
change the result, except for the fine-grained tool streaming beta described
below. Another method or path SHALL NOT reach the adapter.

#### Scenario: Official client addresses the namespaced route
- **WHEN** an official Anthropic client uses the namespaced API prefix as its base URL and creates a message
- **THEN** its request reaches the registered handler through the shared host access decision, runtime and telemetry

#### Scenario: Catalog client
- **WHEN** an authorized client uses the named catalog's prefix as its base URL
- **THEN** Messages requests use only that catalog's models and decrypted provider keys, with the canonical catalog model ID in unary and streamed responses
- **AND** an unknown model or catalog fails without calling a provider

#### Scenario: Beta query and headers
- **WHEN** a request targets `v1/messages?beta=true` with an unrelated `anthropic-beta` value and an `anthropic-version` header
- **THEN** the adapter serves it exactly as it would without them

#### Scenario: Wrong method or media type
- **WHEN** a request uses a method other than `POST`, a non-JSON content type, or a content encoding
- **THEN** the adapter returns a fixed Anthropic error document with status 405, 415 or 400 respectively, and no model is selected or called

### Requirement: Model list route on catalog routes

The Gateway SHALL serve `GET v1/models` under
`namespaces/{namespace}/modelcatalogs/{name}/`. A request with an
`anthropic-version` header SHALL receive the Anthropic List Models format; a
request without it SHALL receive the OpenAI List Models format. The header name
is case-insensitive, and the Gateway SHALL NOT validate its value. A successful
response SHALL include `Vary: Anthropic-Version` and `Cache-Control: no-store`.
The route SHALL use the `catalog_anthropic_models`
telemetry label and an Anthropic host-error writer, the shared parent catalog
validation and catalog access decision, and declare `get` access on
`ModelCatalog/config`, the check catalog discovery declares, granted by
`aigateway:modelinvoker`. The namespace routes SHALL NOT serve it. The route
SHALL list through the same stack-catalog listing as catalog `config`, so the
listed IDs, the provider inventory admission and the 30-second inventory cache
are those of catalog discovery, and the route SHALL start no provider listing of
its own. A refused caller SHALL get the permission document before anything is
listed.

#### Scenario: Claude Code discovery request
- **WHEN** an authorized caller sends `anthropic-version` and requests `GET v1/models?limit=1000` on a catalog with a model `team-model` that has the alias `team`
- **THEN** the response is `200` with `Content-Type: application/json` and `Cache-Control: no-store`, and its `data` holds one entry for `team` and one for `team-model`, in ascending ID order
- **AND** the request for that canonical path is not redirected, and the request calls no provider unless catalog discovery would

#### Scenario: Catalog serves unlisted models
- **WHEN** the catalog has a `serveAllModels` provider whose inventory adds eligible qualified selectors
- **THEN** the list contains the IDs catalog `config` lists, plus one entry for each alias, within the same budgets, and a warm inventory cache serves both routes without another provider request
- **AND** an unavailable provider leaves the configured IDs in the list, without upstream error details

#### Scenario: No client filter
- **WHEN** the catalog serves an ID that contains neither `claude` nor `anthropic`
- **THEN** the list still contains it; a client that filters entries applies its own rule

#### Scenario: Empty catalog
- **WHEN** an authorized caller sends `anthropic-version` to a valid catalog with no listed models and no provider serving unlisted models
- **THEN** the response is `200` with `{"data":[],"first_id":null,"has_more":false,"last_id":null}`

#### Scenario: Refused caller, missing parent or failed catalog
- **WHEN** the caller is refused, the parent catalog is missing or mismatched, or the stored catalog fails its checks or lacks a provider credential
- **THEN** the response is a fixed Anthropic error document with status 403, 500 or 424 respectively, naming no provider and echoing no key, and nothing is listed for a refused caller

#### Scenario: Wrong method
- **WHEN** a request uses `HEAD` on the route
- **THEN** the response is `405` with `Allow: GET`, and nothing is listed

#### Scenario: Listing fails or panics
- **WHEN** the listing panics or fails for a reason other than the stored catalog's checks
- **THEN** the response is the fixed `500` `api_error` document with `Cache-Control: no-store`, naming no provider

#### Scenario: Catalog larger than one page of the client
- **WHEN** the catalog serves more than 1,000 IDs, aliases included, and an Anthropic client requests `limit=1000` with `anthropic-version`
- **THEN** the response holds the first 1,000 entries in ID order with `has_more` true, and guidance says that a client that does not follow `has_more` misses the rest

### Requirement: Anthropic List Models entries and pagination

In the Anthropic format, each entry SHALL carry the fields the Anthropic API returns for a model: `type`
`model`, `id`, `display_name`, `created_at`, `lifecycle`, `capabilities`, `line`,
`max_input_tokens`, `max_tokens`, `deprecated_at` and `retires_at`, plus
`description` when the catalog has one. The Gateway does not hold release dates,
capabilities, limits or retirement schedules, so it SHALL report `created_at` as
the epoch `1970-01-01T00:00:00Z` that the API allows for an unknown release date,
`lifecycle` as `active`, and the other fields as `null`. A canonical entry's
`display_name` SHALL be the model's name, or its ID when it has none, and an
alias entry SHALL use the alias as its `display_name`. Aliases SHALL be separate
entries that carry the model's description.

The response SHALL carry `data`, `first_id`, `has_more` and `last_id`, and SHALL
accept `limit`, `after_id` and `before_id`. `limit` SHALL default to 20 and range
from 1 to 1000. Entries SHALL be ordered by ascending ID. `after_id` SHALL return
the page of entries whose ID sorts after it, `before_id` the page that ends
immediately before it, and a cursor ID absent from the list SHALL position the page
in the same order. `first_id` and `last_id` SHALL be the first and last ID of
`data`, `null` when it is empty, and `has_more` SHALL report whether entries remain
in the direction of the request. A `limit` that is not an integer from 1 to 1000, a
request that carries both cursors, and a query that does not parse SHALL fail with
the fixed `invalid_request_error` document and no listing. Other query parameters, including `lifecycle`, and other headers, including
`anthropic-workspace-id`, SHALL be accepted and SHALL NOT change the result.

#### Scenario: Entry shape
- **WHEN** a catalog model named `Team model` with a description and the alias `team` is listed
- **THEN** the `team-model` entry has `display_name` `Team model`, the `team` entry has `display_name` `team`, both carry the description, `created_at` is the epoch, `lifecycle` is `active` and the remaining Anthropic fields are `null`

#### Scenario: Limit
- **WHEN** the catalog serves 30 IDs and a request sets `limit=3`, omits `limit`, or sets `limit=0` or `limit=1001`
- **THEN** the responses hold 3 entries with `has_more` true, 20 entries with `has_more` true, and a fixed `400`, with no listing for the last

#### Scenario: Paging forward and backward
- **WHEN** a client pages with `limit=2` and `last_id` as the next `after_id`, or with `first_id` as the next `before_id`
- **THEN** it visits every entry once in the corresponding direction, and `has_more` is false on the last page
- **AND** the pinned official Anthropic Go client pages the same way

#### Scenario: Recorded differences from the Anthropic API
- **WHEN** a client compares this list with Anthropic's List Models API
- **THEN** the list is ordered by ID rather than by release date, reports no capabilities, limits or lifecycle changes, ignores the `lifecycle` filter, the `anthropic-version` value and the `anthropic-workspace-id` header, accepts an unknown cursor ID, rejects an out-of-range `limit` and both cursors together with a fixed `400`, adds `description`, and lists aliases as entries
- **AND** Anthropic's handling of an out-of-range `limit` and of an unknown cursor is not verified, and errors carry no `request_id`

### Requirement: Platform authentication and credential separation

The Gateway SHALL NOT authenticate Messages callers itself. The Grafana platform
authenticates the caller before the plugin runs, and the Gateway SHALL apply the
host's access decision as for every other route. Clients SHALL send the Grafana
credential as an `Authorization: Bearer` token; the platform rejects `x-api-key`
before the plugin sees it. An incoming credential SHALL NOT be used as, or
forwarded as, a provider credential; provider credentials come from the
Gateway's configuration.

#### Scenario: Bearer token
- **WHEN** a client sends a valid Grafana service-account token as a bearer token
- **THEN** the request is served using the configured catalog models

#### Scenario: API-key header
- **WHEN** a client sends the Grafana token only in `x-api-key`
- **THEN** the platform refuses the request, the Gateway makes no provider call, and the client documentation tells Anthropic clients to use a bearer token instead

#### Scenario: Host refuses access
- **WHEN** the host's access decision refuses the caller
- **THEN** the adapter's host-error writer returns a fixed Anthropic permission error before the body is read

### Requirement: Messages request subset

The adapter SHALL decode the request with ordinary Go JSON behavior and SHALL
require `model`, a positive `max_tokens` and at least one message. It SHALL map
system text given as a string or text blocks, user and assistant turns given as
a string or content blocks, `text`, `tool_use` and `tool_result` blocks, client
function tools, tool choice, `stop_sequences`, `temperature`, `top_p`, `top_k`
and `stream`. The adapter SHALL apply `output_config.effort` as described below.
A `system`-role message after the first message SHALL be mapped to
a system message at that position. A tool declaration without an input schema
SHALL get an empty object schema. Unsupported requested semantics SHALL fail
with a fixed invalid-request error before model resolution.

#### Scenario: Parallel tool use disabled
- **WHEN** a request sets `disable_parallel_tool_use` in its tool choice
- **THEN** the adapter applies it through the call's option translator for each target, as the inverse of the OpenAI and OpenAI-compatible parallel-call options and as Anthropic's own option, and a request that does not set it adds no parallel-call option

#### Scenario: OpenAI storage disabled
- **WHEN** any Messages request selects an OpenAI or OpenAI-compatible target, including a fallback
- **THEN** the translator sets `store: false` in that target's namespace regardless of whether parallel tool use was specified

#### Scenario: Text block boundaries
- **WHEN** system text or a system-role message contains multiple text blocks
- **THEN** each nonempty block becomes a separate system message in order
- **AND** text blocks in a tool result are joined with a newline, retaining the result's error status

#### Scenario: Client tool continuation
- **WHEN** history contains an assistant `tool_use` block followed by a user `tool_result` block with the same ID
- **THEN** the adapter maps the result to that tool's name and ID, preserves message order, and leaves tool execution to the client

#### Scenario: Orphan or misplaced tool blocks
- **WHEN** a `tool_result` names no earlier `tool_use`, or a `tool_use` block appears outside an assistant turn
- **THEN** the request fails with a fixed invalid-request error and no provider is called

#### Scenario: System message inside the conversation
- **WHEN** a request carries a `role: "system"` message after a user message
- **THEN** the adapter maps it to a system message at that position instead of failing

#### Scenario: Unsupported content
- **WHEN** a request contains an image or document block, a server or built-in tool, or a tool choice type the adapter does not know
- **THEN** the request fails with a fixed invalid-request error and no provider is called

#### Scenario: Required fields
- **WHEN** `model`, `max_tokens` or `messages` is missing or invalid, or the body is not valid UTF-8 JSON
- **THEN** the request fails with a fixed invalid-request error

### Requirement: Output effort

The adapter SHALL accept `output_config.effort` values `low`, `medium`, `high`,
`xhigh` and `max`. Only Anthropic candidates SHALL receive the value unchanged
as the `effort` provider option, including fallback attempts. OpenAI Responses
and OpenAI-compatible candidates SHALL ignore inbound effort and preserve their
existing provider effort options. A non-retryable provider HTTP 400 SHALL stop fallback.

#### Scenario: Effort on a mixed fallback chain
- **WHEN** a request sets `output_config.effort` to `high` and falls back from Anthropic to OpenAI Responses or OpenAI-compatible
- **THEN** the Anthropic attempt receives `effort: high`, while the next candidate receives no effort derived from the request and does not inherit the previous attempt's translated options

#### Scenario: Effort on a non-Anthropic target
- **WHEN** a valid request supplies effort to an OpenAI Responses or OpenAI-compatible target
- **THEN** the adapter ignores inbound effort, preserves any existing provider effort option, and still translates explicit parallel-tool settings

#### Scenario: Anthropic rejects effort
- **WHEN** an Anthropic target rejects an effort level, which the adapter does not validate per model or clamp, with a non-retryable HTTP 400
- **THEN** the Gateway reports the failure without trying the next candidate

#### Scenario: Effort preserves other settings
- **WHEN** a request supplies effort alongside existing provider options and explicit parallel-tool settings
- **THEN** translation preserves those options without mutating shared candidate state, enabling Anthropic thinking, or changing the requested output-token limit

#### Scenario: Effort omitted or null
- **WHEN** effort is omitted or null
- **THEN** translation leaves any existing effort option unchanged

#### Scenario: Invalid effort
- **WHEN** a request supplies an empty, unknown, differently cased or non-string effort value
- **THEN** the adapter returns HTTP 400 with its fixed invalid-request error before model resolution or provider execution

### Requirement: Accepted fields that are not applied

The adapter SHALL accept `cache_control` on the request, system blocks, content
blocks and tools; `metadata`; `thinking`; `context_management`; `output_config`
fields other than `effort`; `service_tier`; and `thinking` and `redacted_thinking`
blocks in history. It SHALL NOT apply them to the provider call, and SHALL drop
thinking blocks from history. Documentation SHALL list each as a known limitation.
The Gateway SHALL NOT claim Claude Code compatibility, cache-control preservation
or thinking round trips on the strength of this requirement.

#### Scenario: Claude Code request shape
- **WHEN** a request carries cache-control markers, metadata, a thinking configuration, context management, a supported output effort and beta headers
- **THEN** the adapter serves it and applies effort only for an Anthropic target, while the other listed fields remain unapplied

#### Scenario: Limitations are documented
- **WHEN** a reader consults the client guide
- **THEN** each accepted-but-not-applied field and each refused content type is listed with its current behavior

### Requirement: Unary message responses

A non-streaming request SHALL return one Anthropic `message` with `assistant`
role, text and `tool_use` content blocks in provider order, the canonical
catalog model ID, a generated message ID when the provider supplies none,
a stop reason and provider-reported usage. Reasoning content SHALL be omitted.
Unary responses and terminal stream deltas SHALL report `stop_sequence` only
when the mapped reason is `stop_sequence` and the provider reports an exact
match to a nonempty stop sequence from the current request. Otherwise the field SHALL be
null; the adapter SHALL NOT infer a match.
Stop reasons SHALL map: a tool-call finish to `tool_use`, a length finish to
`max_tokens`, a content-filter finish to `refusal`, a stop finish carrying the provider reason `pause_turn` or
`stop_sequence` to that reason, and any other stop to `end_turn`. An
unrepresented finish reason or content part SHALL fail with a fixed upstream
error. Usage SHALL report uncached input, output and, separately, cache read and
cache creation tokens, and SHALL NOT estimate counts the provider omits.

#### Scenario: Text response
- **WHEN** the provider returns text and a normal stop
- **THEN** the response has one `text` block, stop reason `end_turn`, and the provider's token counts

#### Scenario: Tool call response
- **WHEN** the provider returns a client function call
- **THEN** the response has a `tool_use` block with the call's ID, name and JSON input, and stop reason `tool_use`

#### Scenario: Refusal
- **WHEN** the provider finishes with content-filter, including Anthropic's raw `refusal`
- **THEN** unary and streamed messages finish normally with stop reason `refusal`, without an upstream error or client retry

#### Scenario: Cached input
- **WHEN** the provider reports total input tokens with cache read tokens
- **THEN** `input_tokens` excludes the cache read count and `cache_read_input_tokens` reports it

#### Scenario: Provider reports a matching stop sequence
- **WHEN** a response finishes on a caller-supplied stop sequence and the provider identifies the sequence that matched
- **THEN** unary JSON and the terminal stream delta report that string as `stop_sequence`

### Requirement: Unary Messages tool use represents no arguments as an object

For a unary result with a tool-call finish, the Messages adapter SHALL emit a present blank provider argument string as an empty `tool_use.input` object. It SHALL preserve valid objects and SHALL NOT replace absent or malformed input, or blank input in a partial result.

#### Scenario: Completed no-argument tool use

- **WHEN** a unary provider result finishes with a tool call whose arguments are present and blank
- **THEN** the Messages client receives a `tool_use` block with `input: {}`

#### Scenario: Unusable or incomplete input

- **WHEN** unary tool input is absent, malformed, or blank on a partial result
- **THEN** the adapter returns its fixed upstream error rather than creating an input object

### Requirement: Incremental Messages streaming

A streaming request SHALL emit Anthropic SSE events as provider parts arrive:
`message_start`, content block start, delta and stop events, then
`message_delta` carrying the stop reason and cumulative usage, then
`message_stop`. Text SHALL stream as `text_delta` and client tool input as
`input_json_delta`. Each tool input SHALL retain its own block index so
interleaved deltas and deferred end parts address the correct block. A tool
input end SHALL close only the block identified by that part. A lifecycle the
adapter cannot represent, a provider error part, or a runtime failure after the
stream starts SHALL end the stream with an `error` event and no `message_stop`.
Cancellation SHALL cancel provider execution and SHALL NOT synthesize a
successful completion. Frames SHALL be flushed as they are written, and the
response SHALL include `X-Accel-Buffering: no` to disable nginx response buffering.

#### Scenario: Text then tool use
- **WHEN** the provider streams text followed by a tool call
- **THEN** the client receives a text block with its deltas, then a `tool_use` block with its partial JSON deltas, then `message_delta` with stop reason `tool_use` and `message_stop`

#### Scenario: Parallel tool calls
- **WHEN** two tool inputs start before either ends, with sequential or interleaved deltas
- **THEN** each call keeps its own input JSON and block index, each end closes that call's block, and the stream emits `message_stop` after the tool-call finish

#### Scenario: Failure after the stream starts
- **WHEN** the provider reports an error after content has been sent
- **THEN** the stream ends with an `error` event, no further candidate is tried, and no `message_stop` is sent

#### Scenario: Caller cancels
- **WHEN** the client disconnects mid-stream
- **THEN** provider execution is canceled and the adapter writes no completion

#### Scenario: Truncated upstream stream
- **WHEN** the provider closes its stream without a finish part
- **THEN** the adapter emits a fixed upstream-failure `api_error`, not an internal-error message, and no `message_stop`

#### Scenario: Interrupted provider finish
- **WHEN** an otherwise valid `interrupted` finish abandons open blocks, or the provider closes the stream after an otherwise valid `interrupted` finish with no open blocks
- **THEN** the adapter emits its fixed upstream-failure `api_error` where writable without `message_delta` or `message_stop`
- **AND** a finish with an invalid shape, an unfinished tool preview, or open blocks under any other finish reason still fails lifecycle validation

#### Scenario: Interruption between closed segments
- **WHEN** an otherwise valid `interrupted` finish leaves no open blocks and a later valid provider segment completes successfully
- **THEN** the adapter can continue that stream and emits the successful finish only for the later segment

#### Scenario: Setup deadline
- **WHEN** the request deadline expires while the provider stream is being established
- **THEN** the adapter returns HTTP 504 with a fixed Anthropic timeout error before sending any SSE headers

#### Scenario: Setup failure
- **WHEN** the model cannot be selected or the stream cannot be established
- **THEN** the adapter returns a fixed Anthropic error with the mapped status instead of an event stream

#### Scenario: Headers precede SSE events
- **WHEN** the provider stream is established successfully but no Messages event is ready
- **THEN** the adapter SHALL commit and flush SSE response headers without synthesizing a body event

### Requirement: Fixed Anthropic error documents

Every adapter-owned failure SHALL return a fixed document of the form
`{"type":"error","error":{"type":<type>,"message":<fixed text>}}` with no
provider message, response body or header. The runtime's closed failure
categories SHALL map to statuses 400, 403, 404, 424, 429, 499, 500, 502, 503 and
504 with the Anthropic error types `invalid_request_error`, `permission_error`,
`not_found_error`, `api_error`, `rate_limit_error`, `overloaded_error` and
`timeout_error`. Failures that the platform produces before the plugin runs need
not use this document.

#### Scenario: Provider failure carries a secret
- **WHEN** a provider error message or body contains a credential-like value
- **THEN** neither the unary response nor an `error` event contains it

#### Scenario: Unknown model
- **WHEN** the requested model is not in the caller's catalog
- **THEN** the response is a 404 `not_found_error` document that names no provider

### Requirement: Shared limits and no adapter budgets

The adapter SHALL obtain a call from the shared execution runtime and SHALL add
no request-size, output-size, part-count, selection or total-duration limit of
its own. Request size, the incoming route deadline and admission belong to the platform;
the Gateway owns its inference budget, attempts, non-stream response bytes, and
stream idle and drain time.

#### Scenario: Large body without an adapter limit
- **WHEN** a request body is multiple megabytes but within the platform's limit
- **THEN** the adapter reads and maps the whole body and passes it to the shared runtime

### Requirement: Official-client and Claude Code evidence

The adapter SHALL have deterministic tests using the pinned official Anthropic
Go client for unary, streaming, tool-result continuation and error behavior.
Evidence for Claude Code SHALL come from a pinned client version and SHALL name
that version. Tests and documentation SHALL distinguish synthetic evidence,
live-provider evidence and actual Claude Code evidence, and SHALL NOT present one
as another.

#### Scenario: Go client consumption
- **WHEN** the official Go client creates unary and streaming messages through the handler
- **THEN** it assembles text, tool-use blocks, stop reasons and usage as the provider produced them

#### Scenario: Claude Code smoke evidence
- **WHEN** Claude Code runs a multi-turn task with tools against a local Gateway
- **THEN** every `/v1/messages` call succeeds and the recorded evidence names the client version, the backend and whether the model was a stand-in or a live provider

### Requirement: Private client-reported inference hints

On named-catalog inference routes, after parent and access checks and before decoding, the Gateway SHALL attach recognized protocol-specific hints as an immutable private context snapshot. Raw hints SHALL NOT enter provider requests, public extension data or telemetry. Only approved derived customer fields may change; inference, verified identity, request correlation, responses and operator telemetry SHALL remain unchanged.

#### Scenario: Messages recognizes the Claude Code profile
- **WHEN** an authorized named-catalog Messages request has a single `x-claude-code-session-id` with 1–128 bytes from `A-Z`, `a-z`, `0-9`, `-` or `_`, or a single `x-claude-code-request-class` equal to `main`, `subagent`, `workflow`, `compaction` or `auxiliary`
- **THEN** the private context carries the Claude Code kind and each independently accepted, unmodified value into logical model middleware for unary and streaming calls; header names are case-insensitive

#### Scenario: Incomplete or ambiguous hints
- **WHEN** a field is absent, empty, malformed, oversized, unknown, repeated (including different casing or identical values), or comma-coalesced
- **THEN** the Gateway ignores only that field and attaches no hint if neither field is accepted; inference proceeds unchanged
- **AND** without a usable session there is no basis for session grouping, an absent class remains unknown, and no class proves a user turn

#### Scenario: No eligible profile or authorization
- **WHEN** the parent or access check fails, the operation is not named-catalog inference, or the protocol has no recognized profile
- **THEN** the Gateway attaches no hint

### Requirement: Anthropic Messages on Converse candidates

An authorized Anthropic Messages caller SHALL be able to invoke a listed Bedrock candidate in unary and streaming mode, including supported mapped tools and results. Explicit parallel-tool settings SHALL use the Converse adapter's supported Claude mapping when applicable. Adding a Converse candidate SHALL NOT enable direct Messages effort, beta, MCP, skill, server fallback or thinking-history behavior on that candidate.

#### Scenario: Messages-to-Converse native tool round trip
- **WHEN** a Messages request with supported mapped tool use, results or choice selects Bedrock directly or as a configured fallback
- **THEN** the Converse call SHALL receive the supported mapped prompt, tools and settings, not just text or direct-Anthropic controls
- **AND** the caller SHALL receive the existing Messages output subset, including represented tool events, finish and usage in the supported stream lifecycle

#### Scenario: Converse does not reinterpret ignored Messages fields
- **WHEN** a Messages request includes thinking history, an ignored cache-control setting or direct-provider effort and then invokes a Bedrock candidate
- **THEN** the request SHALL retain the existing Messages limitations without inventing a Converse reasoning signature, applying the ignored controls or carrying another candidate's translated options

### Requirement: OpenAI List Models entries

The OpenAI response SHALL be a JSON object with `object: "list"` and a `data`
array. The array SHALL contain the full effective catalog listing in ascending
ID order, including an entry for each alias. Each entry SHALL contain `id`,
`object: "model"`, `created: 0` (unknown Unix creation time), and
`owned_by: "grafana-ai-gateway"`. The response SHALL NOT include pagination
fields and the route SHALL ignore query parameters in this format.

#### Scenario: OpenAI SDK listing
- **WHEN** an authorized OpenAI SDK client lists models without an `anthropic-version` header
- **THEN** it reads the configured IDs, aliases and eligible discovered IDs from one OpenAI list, without following pagination

#### Scenario: Pagination is ignored in OpenAI format
- **WHEN** a request without `anthropic-version` includes Anthropic pagination parameters
- **THEN** the response still contains all effective catalog IDs, with no pagination fields

#### Scenario: Empty OpenAI list
- **WHEN** a request without `anthropic-version` targets an accessible catalog with no effective model IDs
- **THEN** the response is `200` with `{"object":"list","data":[]}`

### Requirement: Client tool input streaming

For streaming Messages requests to Anthropic, the adapter SHALL enable eager
input streaming only for tools that opt in. A tool's explicit
`eager_input_streaming` boolean SHALL override the default from the
`fine-grained-tool-streaming-2025-05-14` token in `anthropic-beta`. The adapter
SHALL NOT forward the caller's beta headers or apply this setting to unary
requests or other targets.

#### Scenario: Ordinary Read tool
- **WHEN** a streaming request declares Read without either opt-in
- **THEN** the native tool omits `eager_input_streaming`

#### Scenario: Individual tool preferences
- **WHEN** one tool opts in and another opts out
- **THEN** only the first native tool carries `eager_input_streaming: true`

#### Scenario: Beta default
- **WHEN** the exact token appears among comma-separated or repeated beta headers
- **THEN** tools with an omitted or null setting opt in and an explicit false still opts out
