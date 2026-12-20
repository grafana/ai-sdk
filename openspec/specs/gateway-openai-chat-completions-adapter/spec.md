# gateway-openai-chat-completions-adapter Specification

## Purpose
Define Chat request mapping, wire responses, error documents and protocol state
over the shared Gateway runtime and host contract. The runtime owns selection,
execution, attempt capture and provider output lifecycle validation. The host
owns access and transport policy. Sequential native segments are refused explicitly,
not silently truncated according to a different protocol's semantics.

## Requirements

### Requirement: Explicit unary request subset

The adapter SHALL decode requests into typed Chat fields for the current clients.
The subset supports text, client-owned functions, structured output, reasoning
effort and sampling settings. Unknown protocol fields, unsupported values
(including multiple choices and storage true) and a prompt without content
SHALL fail before model resolution.
Mapping SHALL enforce collection, byte and numeric bounds and relationships
across fields and messages using the same decoded values.

#### Scenario: Unsupported request feature
- **WHEN** an otherwise valid text request enables storage or includes a field
  for an unsupported feature
- **THEN** the adapter rejects the request before model resolution.

#### Scenario: Function continuation
- **WHEN** history contains an assistant function call followed by its matching
  tool result
- **THEN** the adapter maps the result to that function's name and call ID;
  an orphan result is refused.

#### Scenario: Structured response name and self-contained schema
- **WHEN** a supported JSON schema response format supplies its required name
- **THEN** the mapped provider response format preserves the name's presence;
  local references, unions and nested schema vocabulary are retained. External
  resource loading is disabled during compilation.

#### Scenario: Function with no parameters
- **WHEN** a function declaration omits parameters
- **THEN** the adapter supplies an empty object parameter schema.

#### Scenario: Prompt without content
- **WHEN** no message has non-empty text or a function call, such as a single
  user message with empty content
- **THEN** the request fails with `400 invalid_request_error` before model
  resolution; a prompt with any non-empty text or function call is mapped.

### Requirement: Candidate-local Chat defaults

The adapter SHALL supply an execution.Translator per call, copying options
after request transforms and mapping Chat storage, strictness and explicit
parallel-tool settings for the host-provided native target. Responses and compatible attempts SHALL receive
storage false; omitted/null Chat strict SHALL mean false. The host SHALL
apply translation separately to physical attempts, re-check policy and native
options, and preserve calls without a translator.

#### Scenario: Backend-specific parallel settings
- **WHEN** parallel tool calls are explicitly disabled
- **THEN** translation supplies Responses `parallelToolCalls:false`, Anthropic
  `disableParallelToolUse:true`, or compatible `parallel_tool_calls:false`
  under the target namespace without mutating source options.

#### Scenario: Another protocol uses the model
- **WHEN** a call supplies no Chat translator
- **THEN** the host preserves its options without applying Chat defaults.

#### Scenario: Fallback after tenant defaulting
- **WHEN** a Chat call with tenant defaults falls back to a different native
  protocol
- **THEN** each attempt receives the same resolved generic settings and
  instructions, with its own native translation and no options carried over
  from the previous candidate.

### Requirement: Valid unary results and diagnostics

Unary output SHALL contain one choice, a represented finish reason and truthful
optional usage. Available native identity SHALL replace generated fallbacks.
Supported warnings SHALL remain successful `grafana.warnings` diagnostics.
Unsupported content or inconsistent tool output SHALL fail safely. Strict
structured output SHALL validate on successful stop, not length or
content-filter partial output.

#### Scenario: Native identity is absent
- **WHEN** the result omits native response ID, model ID or timestamp
- **THEN** the adapter supplies each missing field from a generated completion
  ID, the canonical catalog model ID or current time respectively.

#### Scenario: Native identity and warnings
- **WHEN** a valid result provides native response metadata and an unsupported
  setting warning
- **THEN** the response retains that identity and warning without turning the
  otherwise successful result into an error.

#### Scenario: Strict structured output
- **WHEN** a successful stop returns invalid JSON or violates an explicitly
  strict response schema
- **THEN** the adapter returns a fixed upstream error instead of a successful
  completion; partial output ending for length is not required to validate.

#### Scenario: Empty and interrupted completions
- **WHEN** a valid result is empty or a function call ends with length or content_filter
- **THEN** empty text remains a successful completion and partial argument strings retain their terminal reason; complete function output still requires valid arguments and strict-schema compliance.

### Requirement: Host-owned resources and safe failures

The adapter SHALL obtain a Call from execution.Runtime and use Call.Generate
for unary execution. Selection, policy, execution, cancellation and failure
classification SHALL belong to the shared runtime; Chat SHALL map its closed
categories to fixed OpenAI documents. The adapter SHALL add no private
selection/invocation worker, drain, total deadline or transport-byte cap and
SHALL NOT copy raw provider errors, bodies or headers into its errors.

#### Scenario: No adapter-imposed size or duration
- **WHEN** the test host supplies a request and response above the old one MiB
  bound and supplies no deadline
- **THEN** the adapter adds no size cap or deadline and delegates execution to
  the same runtime contract as other adapters.

#### Scenario: Request deadline during generation
- **WHEN** the request deadline expires during cooperative generation
- **THEN** the provider receives the host context and the runtime outcome maps
  to the fixed timeout or cancellation category without resetting a deadline.

#### Scenario: Safe upstream failure
- **WHEN** the runtime classifies a provider failure containing private text
- **THEN** Chat maps its category to a fixed document without copying that text.

### Requirement: Independent Chat handler

The AGPL Chat package SHALL construct an HTTP handler with a non-nil execution.Runtime and translate supported unary and streaming requests to the provider
domain. It SHALL accept relative POST `/v1/chat/completions` with JSON content;
`stream:true` SHALL select streaming. Handler construction SHALL NOT register a production route or supply
authentication; the host owns registration and access.

#### Scenario: Unary request through the official Go client
- **WHEN** the official OpenAI Go client calls the mounted test handler with a
  valid text request and configured model alias
- **THEN** it receives one Chat completion choice with assistant content,
  valid identity and represented usage.

#### Scenario: Streaming through the official Go client
- **WHEN** the official OpenAI Go client requests streaming with usage enabled
- **THEN** it consumes Chat chunks, one finish and one usage-only chunk without
  changing the unary contract.

#### Scenario: Handler route boundary
- **WHEN** a request uses an unsupported method, path, query, encoded path,
  content encoding or non-JSON content type
- **THEN** the handler refuses it before model invocation, with an OpenAI error
  envelope and an Allow header for the method refusal.

### Requirement: Streaming Chat representation

The handler SHALL emit SSE data frames and flush represented text and function
progress without buffering the entire response. It SHALL open with an
assistant-role chunk, emit a valid finish, optionally emit usage with empty
choices, and terminate successful output with `[DONE]`. It SHALL NOT replay
the model call after output is written. Failure SHALL omit `[DONE]` and use a
fixed Chat error where the writer remains usable.

#### Scenario: Text and optional usage
- **WHEN** the provider supplies valid text followed by finish and closure
- **THEN** the adapter emits text chunks, finish, a usage-only chunk when
  requested, and `[DONE]` in that order.

#### Scenario: Premature termination
- **WHEN** the provider stream closes before a valid finish
- **THEN** the adapter emits a fixed upstream error where writable and does not
  emit `[DONE]`.

#### Scenario: Interrupted provider finish
- **WHEN** the provider emits an otherwise valid `interrupted` finish, with or without open content blocks
- **THEN** the adapter emits its fixed `upstream_error` where writable and does not emit a successful finish or `[DONE]`
- **AND** a finish with an invalid shape, an unfinished tool preview, or open blocks under any other finish reason still fails lifecycle validation

#### Scenario: Additional native segment is refused
- **WHEN** another part, metadata, start or finish follows the first finish
  instead of channel closure
- **THEN** Chat refuses the unsupported continuation without a successful
  finish or `[DONE]`; it does not silently truncate or replay the response.

### Requirement: Streaming native identity and diagnostics

The adapter SHALL use available native identity before its first role/content
chunk and fill absent fields with unary fallbacks. Public id/model/created
SHALL remain stable after opening. Later native identity SHALL appear in
`grafana.native_response`; supported stream-start warnings SHALL appear in
`grafana.warnings` without making otherwise valid output fail.

#### Scenario: Early and late identity
- **WHEN** response metadata arrives before or after the first content
- **THEN** early metadata supplies public identity, while late metadata uses
  the extension without changing the identity of later chunks.

### Requirement: Streaming function and structured-output rules

The adapter SHALL assign each function one stable tool index, emit its initial
ID/name/type once and forward argument fragments once. Final arguments SHALL
match the represented stream and the declared tool. Chat-specific tool-choice,
parallelism, JSON argument and strict structured-output rules SHALL remain
enforced. Unsupported text-encoded function input SHALL be rejected.

#### Scenario: Fragmented and empty arguments
- **WHEN** a function arrives as start, fragments, end and matching final call
- **THEN** fragments are emitted once; an empty fragment sequence finalized as
  `{}` emits that normalization once.

#### Scenario: Contradicting final call
- **WHEN** the final function input differs from its streamed fragments
- **THEN** the adapter fails safely without a successful terminator.

### Requirement: Chat output represents completed no-argument calls as an object

The native Chat output adapter SHALL represent a present blank unary argument string as `{}` for a complete function call. It SHALL NOT synthesize arguments for a missing unary input or for a partial unary result. A streamed call with a matching start and end, no accumulated argument bytes, and an empty final input SHALL use the same single `{}` argument delta as a call finalized with `{}`. Completed output SHALL still pass argument and strict-schema validation.

#### Scenario: Complete unary no-argument function

- **WHEN** a completed unary function call has a present empty or whitespace-only argument string
- **THEN** Chat emits the string `"{}"` if the declared tool accepts the empty object

#### Scenario: Streamed no-argument function

- **WHEN** a function finalizes with an empty string after an empty argument sequence
- **THEN** Chat emits exactly one `{}` argument delta
- **AND** a strict schema requiring a field still rejects successful completion

#### Scenario: Nonempty streamed fragments

- **WHEN** the accumulated argument sequence contains whitespace bytes but no JSON object
- **THEN** the adapter does not normalize those bytes into `{}` and cannot successfully complete the tool call

### Requirement: Streaming runtime ownership

The handler SHALL use Call.Stream, Stream.Next and Stream.Close for setup,
wait outcomes, cancellation and drain. It SHALL NOT implement a private setup
worker, idle timer or drain loop. Runtime idle accounting SHALL follow native
part activity, including metadata; Chat SHALL retain framing, commitment and
its representation state. The shared runtime SHALL validate provider output
lifecycle rules; Chat SHALL retain its protocol representation checks.

#### Scenario: Runtime activity owns idle
- **WHEN** native metadata or reasoning parts arrive within each runtime idle
  interval but produce no Chat text
- **THEN** the runtime activity policy applies without a second Chat-visible
  progress timer; the effective execution deadline remains in force.

#### Scenario: Cleanup through the runtime
- **WHEN** streaming setup fails or the handler ends after acquiring a stream
- **THEN** runtime setup handling and Stream.Close own provider cancellation
  and bounded drain without a second consumer in Chat.

#### Scenario: No duplicate transport bounds
- **WHEN** valid output contains a large frame or many parts
- **THEN** Chat restores no frame, total-byte or part-count limits and uses
  shared runtime waits and host context.

#### Scenario: Headers precede SSE events
- **WHEN** the provider stream is established successfully but no Chat event is ready
- **THEN** the adapter SHALL commit and flush SSE response headers without synthesizing a body event
- **AND** setup failures SHALL retain the mapped HTTP error path before commitment

### Requirement: Response writers without socket deadlines

The handler SHALL flush SSE through the response controller and accept a
writer that does not support socket write deadlines. Where supported, write
deadlines SHALL honor the host request deadline when present and react
to cancellation. Unsupported write deadlines SHALL NOT alone reject a valid
stream; host transport cancellation remains required for plugin writers.

#### Scenario: Flush-capable writer without deadline support
- **WHEN** the response writer supports flushing but reports unsupported write
  deadlines
- **THEN** a valid stream is flushed and completes with `[DONE]`.

#### Scenario: Supported socket deadlines
- **WHEN** the writer supports socket deadlines
- **THEN** the handler retains host deadline and cancellation behavior without adding or
  clearing a host timeout.

### Requirement: Represented Anthropic start metadata

The adapter SHALL discard a custom part whose kind is exactly
`anthropic.message_start` without emitting its raw payload or treating it as
represented progress. Canonical response metadata SHALL remain the source of
native identity. Other custom kinds SHALL continue to fail safely without a
successful stream terminator.

#### Scenario: Anthropic start metadata beside canonical identity
- **WHEN** canonical response metadata and an `anthropic.message_start` custom
  part precede valid text and finish
- **THEN** the adapter preserves native identity, emits the text and completes
  with `[DONE]` without exposing the custom payload.

#### Scenario: Unknown custom kind
- **WHEN** a part uses `anthropic.other` or another provider's custom kind
- **THEN** the adapter emits a fixed error where writable and omits `[DONE]`.

### Requirement: Chat registration through the host contract

The host SHALL use one Chat handler on its shared runtime and a Chat error
writer on both namespaced POST routes: `/v1/chat/completions` and
`/modelcatalogs/{name}/v1/chat/completions`. Their labels SHALL be
`chat_completions` and `catalog_chat_completions`, respectively. Chat SHALL
reuse host access, telemetry, catalog parent checks, selection, execution
and drain.

#### Scenario: Official SDK addresses the namespaced route
- **WHEN** an official OpenAI client uses the namespaced API prefix ending in
  `/v1` as baseURL and calls Chat Completions
- **THEN** its request reaches the registered Chat handler through the shared
  host middleware and runtime.

#### Scenario: Official SDK addresses a stored catalog
- **WHEN** an official OpenAI client uses the catalog API prefix ending in
  `/modelcatalogs/{name}/v1` as its base URL and calls Chat Completions
- **THEN** its request reaches the same Chat handler through the catalog
  parent check and shared runtime.

### Requirement: Shared access and error boundaries

Namespace Chat SHALL preserve the host's configured/BYOK/refused decisions.
It SHALL use the operator catalog for configured callers and expose no BYOK
controls. Catalog Chat SHALL use the catalog language-model route's role,
parent check and access decision and use only the named catalog and its
decrypted keys. Plugin host errors SHALL use Chat envelopes; pre-plugin
failures MAY use the platform format.

#### Scenario: Configured callers
- **WHEN** a self-hosted user/service account or an allowlisted internal
  caller in either mode makes a valid Chat request
- **THEN** the shared selector uses configured catalog models.

#### Scenario: BYOK-only caller cannot obtain the catalog
- **WHEN** a cloud user/service account classified as BYOK sends a namespace Chat request
  without request-scoped provider controls
- **THEN** the shared selector returns invalid BYOK mapped to HTTP 400 and
  makes no native provider request.

#### Scenario: Host refuses account access
- **WHEN** host policy refuses the caller before reading its body
- **THEN** Chat's host-error writer returns its fixed permission document.

#### Scenario: Platform rejects before the plugin
- **WHEN** platform authentication or transport limits reject a request
- **THEN** the response need not use a Chat error envelope.

#### Scenario: Catalog and operator catalog share a model alias
- **WHEN** a caller permitted to invoke the named catalog requests the alias
  on the catalog Chat route
- **THEN** only the named catalog's candidates and keys are used, regardless
  of Gateway access mode.

#### Scenario: Plugin receives a missing or mismatched parent identity
- **WHEN** the platform-supplied route parent is missing or does not identify
  the requested catalog
- **THEN** the plugin returns the fixed Chat 500 document before reading
  the request body.

#### Scenario: Invalid catalog or disallowed native endpoint
- **WHEN** a stored catalog fails validation, has a missing decrypted key,
  or specifies an endpoint disallowed by stack-catalog policy
- **THEN** Chat returns the fixed 424 catalog-configuration outcome, with no
  provider I/O or catalog details.

### Requirement: Official Chat clients through the plugin protocol

Official OpenAI Go and TypeScript clients SHALL exercise the built plugin via
the test-only platform host using delegated test identities and synthetic
native providers. Evidence SHALL cover unary/streaming, tools/structured
output, native diagnostics, fallback and cancellation, and SHALL distinguish
mapping/protocol-hop proof from live-provider or deployed-Grafana acceptance.

#### Scenario: Go and TypeScript SDK consumption
- **WHEN** the exact pinned clients invoke the represented Chat subset through
  the protocol test host
- **THEN** they consume unary responses and streamed chunks and the native
  providers receive backend-specific per-attempt Chat translations.

#### Scenario: Incrementality and cancellation
- **WHEN** the synthetic provider delays between text fragments or blocks
  until the caller cancels
- **THEN** the client sees incremental output and cancellation reaches the
  provider through the shared runtime and plugin host.
- **AND** the TypeScript held-stream test SHALL show that the native connection
  is open and unterminated before caller abort and disconnects before native
  completion or test teardown. Normal completion SHALL NOT count as cancellation.

#### Scenario: Authenticated namespace routing
- **WHEN** a caller authenticated by the test host probes the namespace
  Chat Completions path with an undeclared method, requests the undeclared
  namespace model-listing path, or submits an invalid Chat Completions POST
- **THEN** the test SHALL distinguish method rejection, the missing route,
  and Chat request validation by status and body, with no native provider
  invocation. An unauthenticated rejection SHALL NOT count as routing evidence.

#### Scenario: Official SDK calls catalog in both Gateway modes
- **WHEN** an official OpenAI client uses a delegated service-account identity
  to call a saved catalog through the built plugin in self-hosted and cloud
  access modes
- **THEN** unary and streamed completions succeed and the synthetic native
  provider receives the catalog model and key, not the operator's. The test
  does not attest to secure value availability in a deployed Grafana Cloud.

### Requirement: Extension outcomes on Chat

Chat calls SHALL run the shared extension pipeline for the source's key
ownership and the call's namespace. The Chat adapter SHALL use fixed error
envelopes for extension denial and fail-closed unavailability without
publishing extension details.

#### Scenario: Applicable operator and tenant extensions
- **WHEN** an operator extension applies to the key ownership on either Chat
  route, or a customer-key tenant extension is enabled for a catalog call
- **THEN** the applicable extensions run through the shared pipeline; a
  customer-key-only extension does not run for an operator-key call.

#### Scenario: Extension stops the call before model invocation
- **WHEN** an applicable extension denies the request or fails closed before
  unary invocation or streaming setup
- **THEN** Chat returns HTTP 403 or 503, respectively, before provider I/O.

#### Scenario: Extension stops a stream after visible output
- **WHEN** a response inspector denies a part or fails closed after Chat has
  streamed visible output
- **THEN** Chat withholds that part, emits a fixed SSE error with code
  `permission_denied` or `unavailable` respectively, and ends without
  replay, a successful finish, usage chunk or `[DONE]`.

### Requirement: No Chat execution overview

Chat SHALL NOT publish the Gateway execution overview on either mount. This
does not remove existing Chat diagnostics or change ProviderWire.

#### Scenario: Chat fallback succeeds
- **WHEN** Chat produces a unary or streamed completion after a configured
  fallback
- **THEN** it keeps the existing Chat success representation, without
  an attempt list or routing overview.

### Requirement: Chat Completions on Converse candidates

An authorized Chat Completions caller SHALL be able to invoke a listed Bedrock candidate in unary and streaming mode. Each attempt SHALL retain the supported mapped options and history. The adapter SHALL NOT send Responses storage or strict-JSON options to Converse; explicit parallel-tool settings SHALL use the Converse adapter's supported Claude mapping when applicable.

#### Scenario: Chat-to-Converse native tool round trip
- **WHEN** a Chat call selects Bedrock directly or as a configured fallback with a supported function, tool result history or explicit tool choice
- **THEN** the native attempt SHALL receive the supported mapped prompt, function and settings in Converse form
- **AND** the caller SHALL receive represented tool output, finish, usage and identity through the existing Chat subset without new native-only response fields

#### Scenario: Chat Bedrock stream fails after commitment
- **WHEN** the Bedrock candidate fails after the stream commits output or effects
- **THEN** the existing Chat streaming failure behavior SHALL apply and no later candidate SHALL run

### Requirement: Choose the native token-limit field per compatible provider

Each OpenAI-compatible candidate SHALL send the effective Chat output limit
as `max_tokens` by default or as `max_completion_tokens` when its provider
configuration enables `useMaxCompletionTokens`. Both accepted Chat input
fields SHALL produce the same behavior.

#### Scenario: Compatible fallback uses a different field

- **WHEN** a Chat call with an output limit falls back from a provider with
  `useMaxCompletionTokens` enabled to a provider using the default
- **THEN** the primary request sends only `max_completion_tokens` and the
  fallback sends only `max_tokens`, with the same limit
- **AND** this applies to unary and streaming requests

### Requirement: Recorded official Chat streaming evidence

The conformance harness SHALL compare mounted official OpenAI Go and Node
Chat clients against an independently generated direct official SDK
expectation from authentic matching-dialect provider input.

#### Scenario: Native Chat text and usage

- **WHEN** either SDK requests the recorded namespaced Chat text stream through the platform test host
- **THEN** the SDK observes the expected identity, assembled text, terminal reason and usage
- **AND** exactly one translated native request reaches replay with the expected method, route, backend credential and request body

### Requirement: Developer messages and tool text parts

The adapter SHALL accept a `developer` message wherever it accepts a `system`
message and SHALL map it to a provider system message, keeping its position
relative to `system` messages. A `developer` or `system` message after a
non-system message SHALL be refused. The adapter SHALL accept `tool` message
content as a string or as an array of `text` parts, and SHALL map the array to
the tool result text by joining the parts in order. Any other part type in a
`tool` message SHALL be refused.

#### Scenario: Developer instructions
- **WHEN** history starts with a `developer` message followed by a `user` message
- **THEN** the provider prompt starts with a system message holding the developer text

#### Scenario: Developer after the conversation starts
- **WHEN** a `developer` message follows a `user` message
- **THEN** the request fails with `400 invalid_request_error` before model resolution

#### Scenario: Tool result as text parts
- **WHEN** a `tool` message answers an assistant function call with the parts `ab` and `cd`
- **THEN** the provider tool result text is `abcd`
- **AND** an `image_url` part in that message is refused
