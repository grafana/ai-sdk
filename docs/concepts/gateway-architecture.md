# How a request crosses AI Gateway

Suppose your application asks the public model `assistant` to summarize an
incident. The application knows the Gateway URL and its own access credentials.
The operator decides whether `assistant` calls direct Anthropic, Claude on
Vertex AI or Microsoft Foundry, Amazon Bedrock Converse or Mantle Responses,
OpenAI Responses, or an OpenAI-compatible service, and whether it has backup
models. On this configured-account path, the application does not need the
operator's provider credentials. A Vertex connection supplies the account and
location; each model target supplies its publisher and native model ID.
Operator Bedrock Converse and Mantle use the plugin deployment's AWS workload
credentials for listed models only. Foundry uses an explicit HTTPS endpoint
and operator key, with a deployment name on each listed Claude target.
Clients can keep using the same alias. The separate Cloud path accepts
caller-supplied credentials for direct Anthropic, OpenAI, Claude on Vertex AI,
or Bedrock on each request (BYOK).

The protocol the client speaks and the provider the Gateway calls are separate
choices. They still need compatible capabilities: translating a request does
not make a provider support another provider's tools or options. This walkthrough
follows the Gateway plugin backend in `ai-gateway/pkg`. For setup, see
[calling Gateway](../providers/grafana-gateway.md) and
[installing the plugin](../../ai-gateway/README.md). Unfamiliar terms have
[definitions and aliases in the glossary](gateway-glossary.md).

## The pieces and their boundaries

The shipped plugin backend accepts **ProviderWire V4**, used by the Go Grafana provider
and server-side Vercel Gateway client, a **Chat Completions subset** for
official OpenAI clients, OpenCode, and Pi, a **Responses subset** for clients
of the OpenAI Responses API, and an **Anthropic Messages subset** for
official Anthropic clients and Claude Code. These are separate adapters over one execution runtime.
Neither is the
browser UI message stream protocol. A Go application can consume Gateway output
and then produce a separate [UI message stream](wire-protocol.md) for React.

This diagram groups components; it is not a timeline. Authentication wraps the
inbound handler, as the request sequence below shows.

```mermaid
flowchart LR
  subgraph clients[Application servers]
    go[Go Grafana provider]
    ts[Vercel Gateway client]
    chatclient[Official OpenAI clients]
    msgclient[Official Anthropic clients]
  end
  claude[Local Claude Code]
  opencode[Local OpenCode or Pi]
  codex[Local Codex]
  admin[Grafana catalog page]
  signedIn[Signed-in Grafana user]
  setup[Connect coding agent in Grafana]
  catalogRead[Grafana API: ModelCatalog listing]
  appEnabled[Cloud: Agent Observability app enabled check]
  cliSetup[Same-stack Agent Observability setup]
  subgraph gateway[Grafana AI Gateway plugin backend]
    host[HTTP routing and authentication]
    keys[Coding-agent key management]
    health[Health and model picker admission]
    discovery[Authorized catalog discovery]
    catalogIngress[Catalog inference ingress: optional private client hints]
    inventory[Discovery inventory cache]
    probeAdmission[Separate operator and stack probe admission]
    listing[Bounded provider listing transport]
    subgraph ingress[Inbound protocol]
      pw[ProviderWire V4 decoder and response encoder]
      chat[Chat Completions decoder and response encoder]
      responses[Responses decoder and response encoder]
      messages[Anthropic Messages decoder and response encoder]
      modelList[Catalog model list: Anthropic or OpenAI response]
    end
    subgraph shared[Model selection and execution]
      runtime[Execution runtime]
      select[Account-access selection]
      catalog[Public model catalog]
      stack[Stack catalog from the route's ModelCatalog]
      byok[Cloud request accounts: Anthropic, OpenAI, Vertex, or Bedrock]
      compose[Request routing: models, order, only]
      logical[Logical model observation]
      extensions[Extension pipeline]
      tenantcfg[Namespace tenant configuration cache]
      routing[Configured or request-composed ordered candidates]
    end
    subgraph outbound[Outbound provider adapters]
      anthropic[Anthropic Messages]
      vertex[Claude on Vertex AI]
      foundry[Claude on Microsoft Foundry: shared Anthropic adapter]
      openai[OpenAI Responses]
      compatible[OpenAI-compatible Chat Completions]
      bedrock[Amazon Bedrock Converse with SigV4]
      mantle[Amazon Bedrock Mantle Responses with SigV4]
    end
  end
  apis[Upstream model APIs]
  grafanaapi[Grafana API: Middleware resources]
  issuerapi[Grafana legacy API: service accounts, roles and tokens]
  go --> host
  ts --> host
  chatclient --> host
  msgclient --> host
  claude -->|Catalog model discovery and Messages with bearer token| host
  opencode -->|Catalog Chat Completions with bearer token| host
  codex -->|Catalog Responses with bearer token| host
  admin -->|Request health or open model suggestions| host
  signedIn --> setup
  setup --> catalogRead
  setup --> appEnabled
  setup -.->|User follows CLI setup link| cliSetup
  setup -->|Key management and served model listing with Grafana session| host
  setup -.->|User copies personal configuration| claude
  setup -.->|User copies config with explicit model IDs| opencode
  setup -.->|User copies TOML with one default model| codex
  host -->|Verified user only| keys
  keys -->|Use the plugin issuer for the stack| issuerapi
  host --> health
  health -->|shared catalog checks| stack
  host --> discovery
  discovery -->|checked parent| stack
  discovery -->|startup catalog| catalog
  discovery --> inventory
  inventory -->|cache miss| probeAdmission --> listing
  health --> listing
  listing -->|model listings and saved Vertex OAuth| apis
  host -->|namespace inference| pw
  host -->|namespace inference| chat --> runtime
  host -->|namespace inference| responses --> runtime
  host -->|namespace inference| messages --> runtime
  host -->|catalog model list| modelList
  modelList -->|same listing as discovery| stack
  modelList --> inventory
  host -->|catalog inference after parent and access checks| catalogIngress
  catalogIngress --> pw
  catalogIngress --> chat
  catalogIngress --> responses
  catalogIngress --> messages
  pw --> runtime -->|first selects| select
  select -->|private| catalog
  catalog -->|no routing controls| routing
  catalog -->|routing controls| compose
  select -->|Cloud| byok
  select -->|catalog route| stack
  stack --> compose
  byok -->|routing controls| compose
  compose --> routing
  runtime -->|then observes the selection| logical
  logical --> extensions
  extensions --> routing
  extensions --> byok
  extensions -->|tenant extensions| tenantcfg
  tenantcfg -->|read as the plugin| grafanaapi
  byok --> anthropic
  byok --> openai
  byok -->|request service-account key| vertex
  routing --> anthropic --> apis
  routing --> vertex --> apis
  routing -->|Listed operator targets only| foundry --> apis
  routing --> openai --> apis
  routing --> compatible --> apis
  routing -->|Operator workload or saved credentials| bedrock --> apis
  routing -->|Listed operator candidates only| mantle --> apis
```

The plugin backend composes its routes from one route table. Each entry names a
method, a path under the prefix `/apis/{group}/{version}/namespaces/{namespace}`,
a telemetry label, the adapter's handler and the adapter's host-error writer.
Every entry uses the shared access middleware and request telemetry, with
separate namespace and catalog access decisions. A refused caller gets that
adapter's permission document without its body being read. The
production table matches the committed manifest: `GET {prefix}/config` and
`POST {prefix}/language-model`, `POST {prefix}/v1/chat/completions`, `POST {prefix}/v1/messages` and
`POST {prefix}/v1/responses`. A request that matches no entry does no access,
selection or provider work, and is labeled `unmatched`.

The manifest declares a separate `coding-agent-keys` route for key management.
Grafana checks catalog invoke permission before delivering the request. The
Gateway requires a verified user and derives the account name from that user,
not the request body. It calls Grafana's legacy API using the managed plugin
account in the default org, or using a per-stack service credential exchanged
after resolving the Cloud stack URL. Key management does not enter model
selection or execution. A returned key is an ordinary Grafana service account
token: the agent uses it at the Grafana app router, not directly at the plugin.
The Grafana [Connect coding agent page](../guides/connect-coding-agents.md)
uses the browser's Grafana session to list catalogs and, where issuance is
available, manage the user's key. Otherwise it accepts only a manually supplied
service account token. It holds the new or pasted token only on the page and
produces copyable local configuration. The browser doesn't send inference
requests to verify the setup. In Cloud, the page checks whether the Agent Observability
app is enabled before offering usage tracking. The recording choice changes
only local configuration: it marks which producer should record usage and
adds agent markers for Pi and Codex in Gateway mode. The catalog controls
whether client recording can replace Gateway recording; neither mode changes
the credential or inference route.

Claude Code discovers models through the Anthropic model list. For OpenCode,
Pi, and Codex, the browser reads the same catalog listing with the signed-in
user's session. It copies the complete list for OpenCode and Pi and one chosen
default for Codex. All four use a bearer token for inference.
See [coding-agent keys](../guides/gateway-authentication.md#manage-a-coding-agent-key).

The manifest also declares two kinds, `ModelCatalog` and `Middleware`. Grafana
stores their objects, and catalog provider keys, itself, and asks the plugin's
admission validators to accept or refuse each create and update. Under
`.../modelcatalogs/{name}` the same route table serves `GET /config`,
`GET /v1/models`, `POST /language-model`, `POST /v1/messages`,
`POST /v1/chat/completions`, `POST /v1/responses`, `POST /health` and
`POST /available-models`.
Grafana reads the catalog as the caller, runs the route's declared access check
(`get` on the declared `modelcatalogs` subresource). The
`aigateway:modelinvoker` role grants discovery and invocation;
`aigateway:catalogwriter` grants health and provider inventory. Chat checks `modelcatalogs/chat-completions`
even though its route tail is `v1/chat/completions`, Responses checks
`modelcatalogs/responses`, and the catalog model list (`v1/models`) checks
`modelcatalogs/config`, the check discovery declares. Grafana then decrypts the
keys and passes the object, its resource
version and the keys with the call. The Gateway checks that this parent is the
catalog the path names before anything else, then decides catalog access. Its
selector builds that catalog's models for the call with `SelectStackCatalog`,
and discovery lists it without building models. Discovery can add qualified
IDs from providers that serve unlisted models. Discovery checks the 30-second
inventory cache before admitting missing inventories. Stack discovery scopes
that cache by catalog revision; operator inventory is scoped to the startup
catalog and uses separate admission. Health and writer inventory share
admission, are live and uncached, and refuse busy requests before provider I/O.
The saved Vertex picker reads publisher IDs without a regional filter or an
invocation check. Explicit Vertex health reads one publisher page and leaves
model targets unchecked. The operator catalog can resolve opted-in direct
provider selectors after listed lookup; operator Vertex stays listed-only.
Without `model_catalog`, the namespace routes list no models. The `Middleware` spec has
one typed member per public tenant type in the `tenanttype` registry, and its
validator checks each member against the tenant extensions the distribution
implements. The registry holds `default-instructions` and `default-settings`,
which the shipped Gateway implements. Stored `Middleware` resources decide, per namespace, which tenant
extensions run and with which configuration: the Gateway reads them through
the host's API access configuration, as the plugin, and caches each namespace
(see step 4 below). Without API access, tenant extensions keep their defaults
and the validator refuses every `Middleware` create and update.

Host failures use a closed set of categories (permission, internal, catalog configuration, and BYOK
discovery unsupported), which each adapter writes in its own format. Discovery
is host-owned: the host lists the catalog for configured callers and returns the
BYOK-discovery error for BYOK callers, and the adapter only projects the listed
models into its document. The catalog model-list adapter uses the host's
stack-catalog lister and the same inventory cache as `config`. Both formats
add an entry for each alias. With `anthropic-version`, Claude Code's
`GET v1/models?limit=1000` receives a paginated Anthropic response without a
redirect. Without the header, the route returns the full effective list in
OpenAI format. The
[host contract](../../ai-gateway/internal/host/doc.go) lists what an adapter
supplies and what the host provides. The plugin host owns transport and any
operational endpoints, so there are no separate listeners and no `/live`,
`/ready`, or `/metrics` routes here. See the
[routes](../../ai-gateway/pkg/internal/gateway/routes.go) and
[plugin composition](../../ai-gateway/pkg/internal/gateway/gateway.go).

The plugin backend's `main` only calls `gateway.Run` from the public
[composition package](../../ai-gateway/pkg/gateway/doc.go), which is v0 and
experimental. `Run` owns the plugin runtime, the plugin ID, the authenticator,
the app provider that receives the host's API access configuration, the
lifecycle events and the final flush, so another Go module can build a
Gateway distribution without repeating or missing any of them. A distribution
passes its [extensions](../guides/gateway-extensions.md) in `Options`; the
shipped backend passes `DefaultExtensions()`, the `default-instructions` and
`default-settings` tenant extensions.

The [Chat Completions adapter](../guides/openai-chat-completions.md) maps its
supported request subset into the same execution runtime. Tenant defaults fill
unset call fields before its call-scoped translator applies defaults per native
fallback candidate. Chat supplies its own response and error projection without
the ProviderWire execution overview. The namespace route uses the operator
catalog for self-hosted users and service accounts and allowlisted internal
services in either mode. It refuses cloud-mode user and service-account calls with
HTTP 400 (`ErrInvalidBYOK`) before native I/O because Chat exposes no BYOK controls.
Catalog Chat uses the named catalog instead, subject to the same parent and
access checks as catalog ProviderWire. Selection, extensions, execution,
cancellation and stream cleanup use the shared runtime and host contract.

The [Anthropic Messages adapter](../guides/anthropic-messages.md) is built the
same way: it maps a text and client-tool subset into the shared runtime and
supplies its own response, stream and error documents. Its translator applies
`disable_parallel_tool_use` per native candidate and `output_config.effort` only
to Anthropic candidates. Other targets retain their configured effort options.
It accepts but does not yet apply the fields that tune only the Anthropic wire,
such as thinking and cache control; the guide lists them. A session of Claude
Code has completed against it, but the adapter is not yet claimed as Claude Code
compatible.

The Responses adapter serves `POST /v1/responses` for clients of the OpenAI
Responses API, as a subset that requires `store: false` and keeps no response
state. The [Codex preview recipe](../guides/connect-coding-agents.md#configure-and-start-codex)
targets this inbound adapter and requires a Codex-compatible Gateway build.
See the [Responses deployment limits](../guides/openai-responses.md#access).

## Follow one request

Imagine `assistant` has an Anthropic primary and an OpenAI backup. The catalog
and its model objects, which carry the canonical identity, are built at
startup; selection below looks up those objects rather than constructing the
whole chain for every request. The runtime then wraps the selected model in the
extension pipeline and the logical observers, which are also built at startup,
once for each call. This sequence
follows the private configured-account path; Cloud selection is described below.

```mermaid
sequenceDiagram
  participant C as Application client
  participant H as HTTP host
  participant W as ProviderWire handler
  participant R as Execution runtime
  participant M as Catalog and wrapped model
  participant P as Native provider API
  C->>H: POST model call with Gateway credentials
  H->>H: Match route and method, authenticate, apply route timeout policy
  H->>W: Authenticated request and caller context
  W->>W: Validate request shape, decode and map
  W->>R: Call with mapped options
  R->>R: Check tool history and apply host request policy
  R->>M: Resolve public model under effective execution deadline
  M-->>R: Canonical model and configured candidates
  R->>R: Wrap the selection in its extension pipeline and logical observers
  R->>R: Run admit, request transforms and request inspection
  R->>M: DoGenerate or DoStream
  M->>P: Provider-specific authenticated request
  P-->>M: Native result or native stream
  M-->>R: GenerateResult or StreamPart values
  R-->>W: Result, stream parts and failure categories
  W-->>C: JSON result or ProviderWire SSE
  Note over H,M: HTTP and model observations have different scopes
```

1. **The host verifies the caller and the access decision maps it.** HTTP
   telemetry wraps dispatch. Route and method checks happen before the access
   decision; the decision happens before body decoding. The plugin host verifies
   the platform-delegated token against the platform signing keys
   (`GF_JWKS_URL` or `GF_JWKS`, or their legacy names `GRAFANA_JWKS_URL` and
   `GRAFANA_JWKS`). `Decide` then maps the verified token
   and route namespace to account access under the configured `access_mode`
   (`cloud` or `self-hosted`): the token namespace must cover the route
   namespace, then the mode and the token's actor chain select configured, BYOK,
   or refused access. The delegated identity names the caller; provider
   credentials authorize the later native API call. See
   [authentication](../guides/gateway-authentication.md) and the
   [access decision](../../ai-gateway/pkg/internal/auth/access.go).

   Catalog inference routes declare their inbound protocol. After the parent
   and access checks, a shared ingress step looks for a recognized client
   profile before decoding the body. Messages accepts Claude Code's
   `x-claude-code-session-id` and optional `x-claude-code-request-class`.
   Chat Completions accepts `x-opencode-session-id` for OpenCode or
   `x-session-affinity` with the exact `X-Grafana-Coding-Agent: pi` marker.
   Responses accepts Codex's `session-id` with the exact
   `X-Grafana-Coding-Agent: codex` marker.
   A request class alone does not enable grouping or identify a user turn.
   A call with both valid Chat Completions profiles stays generic.
   The validated snapshot stays in private Go context; raw hints do not enter
   provider requests, public extension data or telemetry. The local app-SDK
   mount does not enforce Grafana's catalog RBAC or prove deployed header
   forwarding or stock-client emission.
2. **ProviderWire translates the request.** The handler validates protocol
   headers and reads the whole UTF-8 JSON body within the host's route bound.
   The request schema checks required members, nullability and tagged shapes;
   it does not inspect the contents of opaque JSON. Go decoding and mapping
   check representability and supported capabilities as they build
   `provider.CallOptions`. The execution runtime then checks tool-call history,
   refuses credential-bearing call headers and removes the call-level
   `gateway` options for the selector. Other provider-option namespaces retain
   their spelling and values during mapping. See the
   [handler](../../ai-gateway/providerwire/v4/handler.go) and
   [request mapper](../../ai-gateway/providerwire/v4/request.go).
3. **Selection resolves a public name.** The shared
   [execution runtime](../../ai-gateway/internal/execution/runtime.go) selects
   and invokes the model for every API adapter, on the request goroutine. The
   Gateway's inference budget covers selection, all provider attempts, and
   stream consumption. An earlier incoming deadline wins. The budget does not
   reset on fallback. One access-aware selector, `NewSelector`, serves every
   caller, so each adapter needs one runtime. For configured access it
   delegates to `CatalogSelector` to resolve `assistant` or an alias to its
   canonical model. When the call carries `gateway.models`, `order` or `only`,
   the selector instead resolves every named model through the catalog and
   composes one request chain: each model's candidates in order, filtered by
   `only` and then moved to the front by `order`, with repeated models and
   destinations skipped and at most 8 attempts. Both catalogs try eligible
   direct-provider `instance/model` selectors only after listed lookup misses.
   Operator Vertex and Foundry stay listed-only; saved Vertex uses
   `instance/anthropic/model`. Foundry's `azure` routing slug and configured
   Claude model ID describe the candidate; the native request uses its
   deployment name, which is not used as normalized response identity. Both the full selector and backend ID must fit
   the shared public-ID rule. Unlisted candidates inherit neither Anthropic
   policies nor fallbacks from listed routes. The operator catalog reuses
   prebuilt listed candidates and builds only unlisted candidates retained by
   the plan. Unlisted operator calls keep the qualified canonical identity,
   but use the fixed Prometheus model label `unlisted`.
   A stack-catalog selection validates its verified parent each time, refuses
   `gateway.byok`, and builds retained candidates with that catalog's keys.
   Operator Bedrock Converse and Mantle stay listed-only. Saved Bedrock can opt in to literal
   model IDs and ARNs, with equivalent block entries compared by their exact
   final ID on the same instance. It signs Converse and bounded control-plane
   listings with its own SigV4 bundle and source region. The check reports
   listing evidence, not inference access; listing never gates invocation.
   Saved Vertex passes only the bare model ID to the native adapter, with a
   call-scoped token source built from the named instance's decrypted
   service-account credential. No operator credential or deployment identity
   is used. Saved discovery can add qualified Vertex hints from observed rows with
   documented IDs at the saved location, after opt-in, shadow and blocklist
   checks. Operator discovery does not probe Vertex, Bedrock Converse, Mantle,
   or Foundry. Stack-catalog providers that support custom endpoints still require
   an entry in the operator's `custom_endpoints` list before model construction.
   Native OpenAI requires HTTPS in operator catalogs, saved catalogs, and BYOK;
   an allowlist match does not override that requirement.
   Every selection names its
   source, `operator-catalog`,
   `stack-catalog` or `request-byok`. Invalid or unknown
   controls fail here, before any provider call. This private path refuses
   request credentials; its caller cannot switch to request accounts. See
   [service selection](../../ai-gateway/pkg/internal/service/selection.go),
   [request routing](../../ai-gateway/pkg/internal/service/routed.go),
   [catalog selection](../../ai-gateway/internal/execution/selection.go), and the
   [catalog guide](../../ai-gateway/docs/model-catalog.md).
4. **The wrapped model performs the call.** After selection, the runtime wraps
   the selected model once in the logical observer chain of the selection's
   source: the same observers for a configured, aliased or routed call, a
   BYOK chain with its own log redaction for request accounts, and a
   stack-catalog chain whose metrics use the fixed model `catalog` and whose
   logs and exports name the catalog. Inside the observers and outside the
   selected model, the [extension pipeline](../guides/gateway-extensions.md)
   runs the distribution's extensions that apply to the call's key ownership.
   Every extension, operator or tenant, is built once at startup. The shipped
   tenant extensions apply to every call, so the shipped Gateway reads every
   namespace it serves. When a tenant extension applies, the pipeline first resolves the call namespace's
   configuration from a cache that reads the namespace's `Middleware`
   resources as the plugin, never as the caller, on its own context and
   timeout. It decodes the namespace's configuration once per change and
   passes it to each call, refreshes in the background after a one-minute
   TTL, and never falls back to a default when a read fails. The phases are
   admit, request transforms with a host policy check after each, request
   inspection, then response inspection on each output part and one
   asynchronous observation. Every phase sees the caller, including its
   identity UID, the requested and canonical model, and the planned candidates;
   the observation also gets the physical attempts, read from the same attempt
   capture as the execution overview. A refusal before the model makes no provider call
   and records no attempt, and fallback never retries an extension outcome.
   Logical observation surrounds the configured primary/fallback chain. Candidate-specific option checks and
   native adapters run within that chain. When the inbound adapter supplied an
   option translator, each candidate first translates its own copy of the call
   options for its native protocol; host policy re-checks the result before the
   candidate's native option validation runs. That validation is per
   candidate: an Anthropic candidate applies its own skills and server-side
   fallback (`serverFallbacks`) policies and, on configured accounts, refuses
   caller container IDs, before its native I/O. Direct Anthropic request
   accounts forward native server-side fallback unchanged. Vertex does not
   forward that option. Foundry refuses active Anthropic server-side fallback
   and skills. The Gateway's ordered candidate fallback is separate.
   An adapter converts common call
   options into its provider's HTTP request and converts the response back into
   SDK values. Native options remain provider-specific; not every candidate
   consumes every namespace. See
   [catalog construction](../../ai-gateway/pkg/internal/service/catalog.go)
   and [model observation](../../ai-gateway/pkg/internal/service/model_observability.go).
5. **ProviderWire returns the result.** Unary calls use `DoGenerate`, then map
   and encode the complete response once before writing success. Streaming calls use `DoStream` and the lifecycle below. This handler
   does not run the SDK's application tool loop: consumer-owned function calls
   return to the application for execution and a subsequent request. Provider
   tools may execute remotely. See the
   [response encoder](../../ai-gateway/providerwire/v4/response.go) and
   [tool guide](../guides/tools.md).

The SDK's high-level `GenerateText` collects `StreamText`; that is different
from the Gateway handler's direct unary `DoGenerate` path. Follow
[the SDK walkthrough](architecture.md) for application orchestration around
these model calls.

## Streaming, failures, and the point of no return

A stream has two distinct commitments. **Candidate selection** means fallback
has accepted one provider. **HTTP response commitment** means the server has
sent the status and headers and can no longer replace them with an HTTP error.

Configured Gateway fallback uses the default
[fallback implementation](../../fallback/fallback.go): it may advance after an
eligible setup failure or a stream that closes before its first part. The first
received part selects the candidate, even if it is only `stream-start` or an
error event. Later errors do not restart the chain. Request-account (BYOK)
fallback uses the same boundary without native SDK retries. OpenAI Responses
can return a setup error during its [startup grace](../guides/fallback-and-registry.md#know-the-streaming-commitment-point),
including after `response.in_progress`. Exact streamed quota exhaustion stops
account selection without changing the public error mapping. When the Gateway
maps the native status to a retryable rate-limit error, a caller retrying the
whole request may invoke the first account again. The SDK's opt-in complete-stream buffering is not enabled for either
Gateway path.

When every candidate fails before selection, the
[execution classifier](../../ai-gateway/internal/execution/classify.go) reports
one category for the chain: the call's own cancellation or deadline first,
otherwise the newest candidate failure that is not a refusal; the chain is an
invalid request only when every candidate refused before native I/O.

ProviderWire uses the stream flow below. The Responses cancellation boundary
is described separately afterward.

```mermaid
flowchart TD
  request[Validate request and select model] --> setup[Call DoStream]
  request -->|rejected| httpError[HTTP error before commitment]
  setup -->|setup fails| httpError
  setup -->|usable stream returned| commit[Commit HTTP 200 and SSE headers]
  commit --> read[Runtime reads and validates the part lifecycle]
  commit -->|flush failure| cleanup
  read -->|valid part, including a finish| frame[Check representation, encode complete SSE frame and flush]
  frame -->|continue| read
  frame -->|representation rejected or native cutoff| terminal
  read -->|provider close after a finish or right after a provider error event| cleanup[Cancel model context and bounded drain]
  read -->|terminal failure, premature close, idle, deadline or cancellation| terminal[Attempt terminal SSE error]
  terminal --> cleanup
  frame -->|write or flush failure| cleanup
```

For configured fallback, `DoStream` waits for candidate selection before
returning the usable stream. For a direct model, the handler may commit HTTP
success before the first provider part arrives. The execution runtime waits for
each part and owns the idle timer and cleanup. It also
[validates the output lifecycle](../../ai-gateway/internal/execution/stream_validation.go)
of every part, seeded from the prompt's tool history: event ordering, response
segments, text, reasoning and tool phases, and the finish preconditions. A
violation ends the stream as invalid output. The runtime also decides how the
stream ends, so every adapter treats a close after a `finish`, or right after a
provider error, the same way. The
[ProviderWire stream encoder](../../ai-gateway/providerwire/v4/stream.go) supplies an empty
`stream-start` when needed, checks its representation and content, such as
valid UTF-8, metadata shape and the JavaScript safe-integer range, and writes
complete `data: <JSON>` frames separated by a blank line.

One provider stream can carry several native responses or messages. Each
`response-metadata` part starts a response segment and each `finish` ends one,
so a stream may contain several of both. A `finish` does not end the stream:
the stream ends when the provider closes it, and that close is clean only
when the last part other than raw parts and provider errors is a `finish`, or
when a provider error follows that part, as the direct provider stream does.
For ProviderWire, idle time, the deadline and cancellation can still end with a
terminal error even after a written `finish`. The Responses adapter instead
stops writing once its request context ends; a caller may see output but no
Responses terminal. A failure while that context is still live can produce
`response.failed` without changing the already committed HTTP status.

ProviderWire preserves an `interrupted` finish after partial text, reasoning or
tool input without adding block ends. Only this finish reason may end a segment
with open blocks, and an unfinished tool result preview still makes any finish
invalid. A later segment may reuse text and reasoning IDs, but it cannot resume
or reuse an abandoned tool input ID. Native Chat Completions, Messages, and
Responses report a provider cutoff as an upstream failure without a success
terminator. Responses emits `response.failed` with `upstream_error`. An
interruption with open blocks always fails on these routes. With closed
blocks, Messages can still render a healthy later segment; Chat and Responses
do not support multiple segments. Other finishes with open blocks remain
invalid. Extension inspection and observation use the same call policy
as the shared lifecycle validator. A finish rejected by that validator is not
inspected; adapter-specific representation checks still run separately. A
valid interruption can reach a response inspector even when the native
adapter ultimately reports it as an upstream failure.

ProviderWire also forwards a text block that a provider leaves open when it
starts another one with a new ID, as the pinned Bedrock provider does for its
imported JSON-tool fixtures. It adds no `text-end` for the earlier block. That
ID stays reserved for the segment and accepts no further delta or end. The newer
block must still end before a `finish` or response metadata, unless an
`interrupted` finish discards it as described above. The rule
applies to every provider and fallback candidate behind ProviderWire, never to
the native Chat Completions and Messages adapters, and reasoning, tool and
segment rules are unchanged.

A provider error event can be followed by more content and a valid finish. It
is different from a handler-terminal failure such as invalid ordering,
premature EOF, an invalid value, or a deadline. After commitment, failures
must be represented in the stream if the writer is still usable; they cannot
change the HTTP status. A disconnected client may receive no final error at all.
Cancellation propagates through contexts, and cleanup drains remaining parts
only within a configured duration. It cannot undo work already
performed by a remote provider or tool.

Grafana's plugin host owns the route timeout policy, request size, admission
and, through the container, process memory. Grafana 13.4+ skips the 60-second
route timeout for the [eight marked inference operations](../../ai-gateway/README.md#request-duration),
whether unary or streaming. These operations also bypass Grafana's ordinary
in-flight request limits where those filters are enabled. Authentication and
authorization are unchanged. Older supported hosts keep the timeout, and other
operations keep their existing host policy. A Grafana or proxy restart can still
interrupt an in-progress request.

The Gateway owns the inference budget (`inference_request_budget`), 8 provider
attempts per request (checked when the catalog loads, when request keys are
decoded and when routing controls compose a chain), 16 MiB per decoded
non-streamed provider response, and stream idle time and cleanup. Each streaming
attempt has up to 10 seconds to receive provider response headers. Unary attempts
have no separate header wait limit; the execution deadline covers headers and
body reads across all attempts. An incoming deadline can only shorten the
execution budget. Bedrock Converse and Mantle
unary and error responses keep the body limit even if they claim a streaming
media type. Successful ConverseStream responses are decoded incrementally and
bounded by frame size and the call lifecycle. Successful Mantle streams use
Responses SSE and share the request's execution budget. Native Responses
(OpenAI and Mantle) bounds each received SSE event at 512 Mi UTF-16 code units.
Anthropic Messages (including Vertex and Foundry) and OpenAI-compatible use
64 Mi units per event. These limits apply after the Gateway's outbound HTTP
body policy. They do not cap total stream size or process memory. No inbound
API adapter rejects or truncates output because of its size. See the
[limits](../../ai-gateway/README.md#limits) for the full list.

## What the observations tell you

One HTTP request can contain several physical provider attempts but one logical
model call. Logs and metrics describe those different scopes. Optional client
execution overviews describe observed selection decisions: configured
identities for configured models, and the requested destination with each
account attempt for BYOK calls. The routing summary next to each overview
groups the same attempts by the models the call's chain was composed from.
For Mantle, routing reports `bedrock-mantle` and execution attempts report
`bedrock-mantle.responses`.
Logs and Agent Observability exports name the calling user or service account
by its typed UID (`caller_identity`); metrics never do. They do not prove that a selected stream completed. Token usage is
provider-reported accounting, not a complete count of all remote work after
retries or interrupted calls.

See [execution overviews and failures](../providers/grafana-gateway.md#inspect-execution-overviews-and-failures)
for access and privacy boundaries, and
[operator observability](../../ai-gateway/docs/text-observability.md) for logs,
metrics, and exporters. Native diagnostics can contain provider-authored text;
summary redaction protects configured API keys, a stack-catalog call's own
keys, and signing material for the current Bedrock attempt. It does not filter
generated content. The pinned TypeScript Gateway client's request metadata may
retain caller-supplied BYOK credentials; do not log the client-owned request
body.

## Customer telemetry contracts

The internal [customer telemetry package](../../ai-gateway/pkg/internal/customertelemetry/doc.go)
defines validation, policy, service-authenticated settings discovery and ordered
delivery for a customer's stack. Cloud Gateway startup can initialize the
customer OTLP delivery controller. Self-hosted deployments can explicitly
opt in to authorized stack catalog metrics only. The shared model observer acquires its
signal leases for unary and streamed inference using customer accounts.
Operator telemetry follows the paths described above.

Stack attribution retains only the verified route namespace. Customer recording
uses it after selecting request BYOK or the stack catalog. Delivery also
requires the signal policy and a write credential.

On authenticated named-catalog inference, exactly one
`X-Grafana-Coding-Agent-Capture: cli` header opts out of customer model
generations and model metrics unless the catalog sets
`spec.allowClientObservabilityOptOut` to `false`. The observer doesn't acquire
a generation lease or attach a model meter. It can still lease the shared
metric pipeline solely for authorized catalog routing counters. The marker
stays at the Gateway, and inference, operator telemetry and audits are
unchanged. See the [catalog guide](../../ai-gateway/docs/model-catalog.md#control-whether-clients-can-opt-out-of-gateway-observability).

The contracts separate three decisions:

| Decision | Source and boundary |
| --- | --- |
| Where can a signal go? | A destination snapshot belongs to the authorized namespace and carries separate endpoints and opaque ingestion identities for generations, traces, metrics, and logs. A missing signal is unavailable. |
| May it be recorded? | An effective policy combines authoritative signal eligibility, mandatory service limits, and optional customer preferences. An endpoint alone grants no permission. |
| Which ingestion authority will it use? | A deployment-owned credential reference and rotation version are independent of recording policy. The contract carries no secret and does not reuse caller authentication or provider keys. |

An eligible signal with no customer preference receives the fixed
`metadata-only-v3` profile. Unknown eligibility, an explicit disablement, and
failed policy reads cannot enable recording. Expired policies and destinations
cannot be used for new recording; snapshots from another namespace cannot be
combined into a delivery target. Future policy resources can supply preferences
through this boundary without requiring a resource for customers using defaults.

The profile permits metadata-only generations and correlated model spans. It
excludes prompt, output, reasoning and tool content, raw errors, arbitrary
attributes, raw request/response data, and provider response identifiers. A stack
catalog generation can identify its selected configured destination.
Customer log recording is disabled even if a log destination is available.

When the Gateway records a customer generation for a named-catalog call with
valid coding-agent hints and a verified user or service account, that generation
carries the closed agent name and a SHA-256 conversation ID. The hash
combines the typed principal, catalog name, base agent and native session ID;
the destination isolates stacks. Claude Code's recognized `subagent` class
changes the generation name to `claude-code/subagent`, not the conversation or
metric label. Ordinary calls keep request-scoped correlation and no agent name.
The generation ID stays unique to the logical call, including across real
resends, and independent of its conversation and request correlation.

For an attributed Cloud service-account call, the generation exporter looks up
the account by the signed numeric subject using the stack-scoped issuer. It
checks the returned ID, org and signed UID and takes the owner UID only from an
exact `coding-agent-<uid>` name. A miss or mismatch omits the owner. The bounded,
cached lookup runs off the inference path. This is account-name attribution,
not proof of who issued the key or used it: a service-account admin can create
or rename an account to match. The owner appears only as `agento11y.user.id` in
generation metadata.

The default metric profile is fixed:

| Instrument | Allowed dimensions |
| --- | --- |
| `gen_ai.client.operation.duration` | Operation name, closed error classification |
| `gen_ai.client.token.usage` | Operation name, input/output token type, constant `inclusive` semantics, and optional base agent (`claude-code`, `opencode`, `pi`, `codex`) |
| `gen_ai.client.time_to_first_token` | Operation name |
| `grafana.gateway.catalog.call.count` | Catalog name, terminal candidate position and outcome |
| `grafana.gateway.catalog.attempt.count` | Catalog name, attempted candidate position and outcome |
| `grafana.gateway.catalog.fallback.count` | Catalog name, terminal fallback position and outcome |

Token usage has no owner, session, repo or branch labels. In Prometheus, the
coding-agent dimensions are `gen_ai_agent_name` and `gen_ai_token_semantics`.

For a stack catalog, the denominator is the number of invocations with an
observed routing decision. To measure fallback rate, divide the increase in
fallback calls by the increase in all catalog calls over the same interval.
Each invocation that reaches a second candidate adds one fallback call, even
when all candidates fail. Filter fallback calls to `selected` to count invocations that selected
a backup. The two call counters use the unit `{call}`. The attempt
counter uses `{attempt}` and counts one routing decision per candidate.
A transport retry inside a candidate stays in that decision. A new client
request starts a new invocation.

The dimensions are `gateway.catalog` (verified catalog name, up to 63 bytes),
`gateway.candidate.position` (1–8 in the routed, deduplicated order) and
`gateway.candidate.outcome` (`selected`, `failed` or `canceled`). Primary
failure is visible at position one. A stream commits when the adapter exposes its first part, which can
be a stream start. A retryable setup error before handoff can advance the
chain. For example, Anthropic can reject an initial native SSE error during
preflight. Anthropic Messages and OpenAI Responses bound their startup lookahead:
they hand off a valid prefix rather than rejecting it when the lookahead budget
is reached. An error after handoff is a stream error and retains the selected
candidate. Canceling before
any candidate decision produces no catalog measurements. Ordinary model calls
also omit these measurements.
Each stack meter aggregates at most 32 series per instrument, including its
overflow series. Overflow retains totals and loses the original dimensions.

On a selected catalog generation, metadata records the position, catalog
name, configured provider instance and, for a listed model, the configured
backend model ID. Names use a bounded DNS identifier. Model IDs allow up to
96 ASCII identifier characters. Unsafe or credential-bearing identifiers
are omitted. The check uses case-sensitive substring matches against whole
stored credential values or whole readable fields, not fragments or alternate
encodings. For saved Vertex, it includes `clientEmail` and `privateKey` from
every Vertex slot in the verified catalog, even those not retained by routing.
A missing required key still fails catalog validation. On successful selection,
a JSON decode error or blank field in any Vertex slot omits the optional catalog,
provider-instance and model identifiers, but preserves decision counts, positions
and outcomes. Only retained accounts are validated for auth, and only attempted
accounts exchange tokens.
Unlisted request model IDs, raw provider responses and error text supply no
identifiers. Provider and model IDs are excluded from metric dimensions.
Usage and first-token measurements depend on available observations.

The internal cache starts empty and resolves an authorized stack on demand through
supplied destination and policy resolvers. Each component has its own validity,
refresh schedule, and shared in-flight lookup. Warm requests can reuse current
snapshots while refresh runs. Canceling a waiting request does not cancel another
request's lookup, and the cache does not retain caller context values or credentials.

### AgentO11y settings discovery

The optional AgentO11y resolver reads the App Platform settings singleton
`/apis/grafana-agento11y-app/v0alpha1/namespaces/<namespace>/app/instance`.
It uses the Gateway service identity and the `grafana-agento11y-app` audience
in the authorized Cloud namespace. The signer and router use fixed,
host-configured endpoints and refuse redirects. The router requires verified TLS.

For an enabled app, `tenantId` and `grafana_instance_id` must each match
the Cloud stack ID in the authorized namespace. Each field accepts a JSON
number or string containing the same canonical positive decimal integer in
the uint64 range. The direct generations API
uses `agento11yApiURL` and `tenantId`. For the supported Cloud OTLP gateway,
marked generation spans, ordinary traces and metrics use `otlpGatewayUrl` with the exact `/otlp/v1/traces` or
`/otlp/v1/metrics` path and the Grafana instance ID as the Basic username. A host
opts each signal in through its allowed HTTPS origins and must supply that
stack and signal's managed write credential reference and version. An absent
reference omits the signal. These identity conventions are specific to these
destination types. The resolver performs no ingestion requests and does not
derive write authority from the settings read, the caller, or catalog credentials.
The app's eligibility applies only to signals configured for this resolver.

One response yields separately versioned destination and policy snapshots
with a common expiry. The controller accepts and publishes the pair together
under the cache lock. Explicit disablement yields a valid non-recording pair.
Only a structured not-found response identifying this singleton establishes
absence. An unqualified 404 is invalid metadata. Authorization refusal and
malformed data revoke the affected snapshots. Rate limits, server errors and
timeouts allow a previous observation to serve only until its original expiry.
The local refresh and upstream caching both affect how quickly a change becomes
visible. Separate configuration sources can still use the independent resolver path.

### Discovery bounds and delivery

Cold lookup waits have a finite metadata timeout. A request with a deadline must
have enough time left for that timeout plus configured inference headroom;
otherwise missing components return a budget outcome without waiting for new
metadata. Any still-valid component remains available with its existing outcome,
and the request counts as activity for idle retention. A missing component still
prevents recording; this does not extend validity. The cache never invokes or
retries inference. Its explicit limits are deployment choices,
not measured defaults or an automatic guarantee of inference latency.

Positive snapshots refresh at the earlier of the configured refresh interval and
half their remaining lifetime, subject to a minimum retry interval. Valid negative
state and failures are rechecked at that retry interval. A short-lived snapshot
can expire before the next allowed attempt; recording then stops until usable
metadata returns. Paired reads use the earlier component refresh schedule.
Transient failure preserves each old snapshot only until its original expiry.
The controller publishes observed disablement, signal removal, authoritative
denial, absence, or invalid data to delivery gates before the cache releases
waiting requests. This includes background observations with no subsequent request. A failed read never restores
recording defaults.

Changes are observable only after refresh; this is not instantaneous revocation.
Already-returned snapshots remain immutable; the controller independently updates
the live gates and never republishes snapshots supplied by requests.

Entry count is bounded, with at most one outstanding resolver call per component
per entry. Background refresh does not extend idle retention. Idle entries are
reclaimed once their actual resolver calls return and their minimum retry
spacing has elapsed. Idle entries retained for that cooldown do not refresh and
still count toward capacity. On a cold lookup at capacity, the cache first
reclaims idle entries. If still full, it replaces the least recently used stack
whose destination and policy lookups both completed as absent or not ready. An
evicted stack may need a fresh settings read before its original retry interval
elapses. Partially ready entries, in-flight lookups and failed reads retain
their slots and retry spacing. Eviction revokes delivery authority even for a held
lease: a recording longer than idle retention can lose telemetry while inference
continues independently. Expiry is published even when refresh is pending or an
idle entry cannot yet be removed. A timed-out call that ignores
cancellation remains charged to capacity and cannot spawn replacement calls.
The owner must close the cache with a finite shutdown deadline; closure cancels
lookups, wakes waiters, and stops admission and maintenance. Once shutdown
has completed, another close succeeds even if its context has expired. Real adapters must
honor cancellation and bound their transports because Go cannot terminate arbitrary
resolver code.

The internal exporter pool owns typed clients through immutable bindings and
recording leases. A controller claims a fixed set of empty pools through typed
deliveries. It publishes current metadata under the cache's existing update lock;
attached pools refuse external updates. Deliveries resolve on demand, then select
the current binding and policy under that same lock. Construction happens outside
it. If rotation or revocation wins the acquisition race, recording is omitted.
Matching transport settings reuse clients
across policy revisions. Selecting a binding for acquisition starts a new pool
idle retention interval. Background refresh preserves the idle deadline of a
matching binding. Changed endpoints, ingestion identities, or credential
versions install new bindings; existing recordings can finish on the old target
while its authority remains valid. Shorter authority also limits retiring clients,
even if capacity prevents creating a replacement; refreshing the successor cannot
extend their deadlines. Stale bindings cannot acquire again. A later acquisition
can recreate a pool-idle binding or retry capacity using current cached metadata,
without another revision or lookup. No extra per-stack publication map is retained.

```mermaid
flowchart LR
  request[Authorized stack demand] --> delivery[Typed delivery]
  delivery --> cache[Private discovery cache]
  resolvers[Independent destination and policy resolvers] --> cache
  signer[Service token signer] -->|Namespace and app audience| settings[AgentO11y settings resolver]
  api[App Platform settings singleton] -->|Enabled state and connection fields| settings
  token[Host-supplied write credential] --> startup[Gateway startup snapshot]
  startup -->|Per-signal references| settings
  settings -->|Paired observation| cache
  cache -->|Accepted update, expiry, eviction| controller[Ordered controller]
  controller -->|Publish without transport I/O| pool[Per-signal pool]
  delivery -->|Acquire current binding and policy| pool
  pool --> lease[Recording lease]
  lease --> sdk[Owned trace or metric SDK]
  sdk -->|Direct pipeline| gate[Export gate]
  sdk -->|Shared metrics| db[(Metric state)]
  db --> publisher[Background publisher]
  publisher -->|Fresh discovery| settings
  publisher -->|Authorized snapshot| gate
  startup -->|Write credential| transport[Verified Basic-auth transport]
  gate --> transport
  transport --> receiver[Signal destination]
```

The host owns this composition. Recording on eligible model routes uses the
verified caller namespace. Opaque revisions do not order publication. The controller
serializes local acceptance, but cannot detect stale remote responses without an
adapter consistency contract. Delivery across signals is not atomic.

Factories resolve the exact deployment-owned credential reference and configure
their supported SDK queues/retries. They must install the pool's export gate at
the real send boundary. The gate checks expiry, bounds each export, and cancels
in-flight sends after revocation. Its HTTP client accepts only the bound endpoint
and refuses redirects. Removing or disabling a signal revokes its current and
retiring clients. Bytes already accepted by the receiver can still be processed.

Current, constructing, retiring, and closing resources all count toward capacity.
Shutdown errors quarantine capacity while the pool is open because complete
teardown is unproven. Pending acquisitions count as activity, including while a
client is being constructed. A build remains active after its last waiter leaves.
Releasing the last recording lease starts a fresh idle retention interval.
Failed construction retains its retry cooldown
across unchanged configuration updates and idle cleanup; a timed-out attempt's
export gate stays revoked even when a later attempt receives a fresh gate.
Idle clients retire; old clients close after their final lease
unless the bounded shutdown period has elapsed. Late construction is cleaned up,
and non-cooperative construction or shutdown remains charged until it returns.
The pool owns no additional payload queue or export retry loop.

### Cloud OTLP host configuration

The host supplies the dedicated trace and metric write credential in
`GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN`. For a mounted Secret, configure
the plugin environment in Grafana with
`gf_plugin_customer_telemetry_token = $__file{/path/to/token}`.
Grafana resolves the file before launching the plugin. The host supplies a comma-separated list of trusted
HTTPS OTLP gateway origins in `GF_PLUGIN_CUSTOMER_TELEMETRY_OTLP_ORIGINS`.
The settings reader uses the App Platform router and API-access token
exchange settings. That service authority is used only to read settings.

The process assigns separate names to its generation, trace and metric credential references
and a random version shared by these references for this startup. Restart the host to load a replacement and keep the
previous credential valid for the intended rollback window. Running processes
retain their original token. A required Secret mount can prevent a new host
from starting if it is missing. An unset or invalid token leaves customer
delivery off while the running Gateway continues serving inference.
Customer delivery
also stays off if OpenTelemetry SDK self-observability is enabled, because it
would report customer pipeline activity to the global meter. The first non-empty
value of `OTEL_GO_X_OBSERVABILITY` and `OTEL_GO_X_SELF_OBSERVABILITY` controls
this check. The SDK treats `true` case-insensitively.

Each stack and signal has separate SDK state. The HTTP transport verifies TLS
using trusted roots and sends Basic authentication only to the exact approved
signal URL. Operator environment headers, proxies, caller tokens, and provider
keys cannot supply ingestion authority. A 401 or 403 suppresses further sends
from the affected exporter for one minute and logs the stack ID and signal.
Shared metrics persist this cooldown across publisher handoffs. A later
snapshot can recover committed metric totals after a failed send. Direct
exports can drop observations after exhausting the transport retry budget. The shared service credential can
have authority for multiple stacks. Verified namespace attribution and the
separate pipeline bindings enforce the application's routing isolation.

### Customer recording on model calls

The shared model observer uses the verified caller namespace for request BYOK
and stack catalog selections. Calls with `configured` access use operator
accounts and skip customer discovery, generation recording and metrics, even
when that stack already has active exporters. A service invoking a stack
catalog route uses `catalog` access and the stack's provider keys. Cold settings
resolution includes the first eligible call. The observer selects generation and metric bindings from
one policy snapshot. Each signal has a separate queue and write gate, including
when a marked generation uses the same OTLP URL as ordinary traces.

The generation middleware emits a single always-sampled root span. This marked span also supplies the customer trace for the call. Its trace ID,
span ID and SDK generation ID identify the same observation. The conversation ID
is the Gateway-generated request correlation ID for generic calls and the
derived session ID for attributed coding-agent calls. The provider is labelled
`gateway`. The customer model label is `byok` or `catalog` according to the
selection. The provider call and operator observers receive their original context, including its sampling state.

The SDK receives the explicit conversation seed and logical identity at start.
At completion it receives normalized usage, finish reason and completion time.
The OTLP projection admits the generation marker and IDs, logical model, stream
flag, usage, finish reason, classified error and selected stack catalog candidate.
It also admits the closed agent name and verified account-name owner where
available. Owner enrichment has a separate bounded budget and is skipped when
the export deadline or authorization leaves no such budget. Content, provider credentials,
raw errors, arbitrary context attributes, events and links are excluded. The
one span represents the whole model stream. The final reported response supplies
usage. EOF, errors and cancellation follow the middleware's completion rules,
and its completion callback releases the model recording leases. An opted-out
stream uses only the routing counter lease, if authorized and available. The
observer releases it after counting the routing decision at stream setup,
without waiting for stream completion.

Model latency and first-content latency use seconds. The first payload observed
by the stream recorder supplies the first-token measurement. Token histograms
report input and output counts as tokens. The metric view filters dimensions
before aggregation and disables exemplars. A periodic reader exports every
30 seconds. Client completion releases the recording without flushing either
shared exporter on the inference path.

The operator counter `grafana_ai_gateway_customer_recording_omissions_total`
counts an omission at discovery or eligibility once per call with `signal="all"`. An eligible signal
whose binding or lease cannot be acquired counts once under `generations` or
`metrics`; the other signal can still record. Reasons distinguish cache
capacity, insufficient lookup budget, pool capacity, construction failures and
timeouts. The counter describes admission to recording. Export happens later.

Controller shutdown stops publication and drains pools within their shutdown
budget. Local tests decode OTLP and exercise namespace isolation and fail-open
inference. Managed write authorization, disable propagation, restart rotation
and queries for stored generations, traces and metrics require development
acceptance.

### Shared customer metric writer

A model request records observations in the local SDK. Once per collection,
the producer commits the increase since its last confirmed snapshot, including
each histogram bucket. No database access or customer metrics HTTP request
is added to inference. Ambient SDK batching cannot split a cumulative snapshot.

```mermaid
flowchart TB
  call[Model call] --> record[Local SDK recording]
  record --> collect[Periodic collection]
  collect --> tx[Commit increments and producer sequence]
  tx --> db[(Shared metric state)]
  timer[Background publisher] --> lease[Renew ownership of shard ranges]
  lease --> list[Page through owned destinations]
  list --> reserve[Reserve a cumulative snapshot]
  db <--> reserve
  reserve --> resolve[Check current policy and destination]
  resolve -->|Authorized| gate[Export gate on each OTLP attempt]
  gate --> receiver[Customer metrics endpoint]
  receiver -->|Success| ack[Confirm the sent revision]
  ack --> db
```

#### Host selection and migration

All names below use the `GF_PLUGIN_CUSTOMER_TELEMETRY_` prefix. The
[host](../../ai-gateway/pkg/internal/gateway/customer_telemetry.go) reads
them once at startup. A storage setting cannot grant permission to record.

| Host | Default for authorized customer metrics | Other options |
| --- | --- | --- |
| Cloud | `METRIC_STORE=mysql` requires `MYSQL_DSN` | Explicit `direct` without a DSN or shard setting during migration only |
| Self-hosted | Export is off. With `SELF_HOSTED_METRICS=true`, `memory` holds up to 64 destinations | Set `METRIC_STORE=mysql` and `MYSQL_DSN` on all replicas for HA |

Self-hosted opt-in is limited to metric-eligible stack catalog routes.
It needs the same dedicated write credential, approved OTLP origins,
App Platform settings read authority and verified `stacks-<id>` namespace
as the Cloud path. Ordinary self-hosted configured accounts do not enter
this pipeline. Opt-in cannot enable customer traces or generations. The
operator Prometheus endpoint is unchanged. Memory resets on restart and
cannot coordinate multiple processes.

Mount `MYSQL_DSN` as a secret with the driver format
`user:password@tcp(host:port)/database`. Query options are rejected.
Remote TCP connections require verified TLS. A literal loopback IP permits
a local proxy. The host owns a lazy pool with at most eight open connections.
Set `METRIC_SHARDS` only for MySQL. The default is 8 and the valid range is
1 through 256.

**Before upgrading a Cloud host**, provision the schema and DSN or explicitly
select `direct` to preserve the earlier behavior. A missing DSN in MySQL mode
or invalid combination disables customer metrics. Independent signals and
inference remain available. There is no automatic fallback on database
errors. Old and new writers for one destination must never overlap. Stop
the previous metric writers before starting the new mode. On rollback,
stop the publishers before restoring direct export. Do not replay aggregate
state from an earlier activation without verifying its authorization.

#### Storage and recovery

The shared key hashes the verified stack, signal, endpoint and ingestion
identity. The record retains the stack namespace for fresh discovery and
approved dimensions including eligible catalog names. Treat these rows as
customer data. Credentials and per-request content stay out of storage.
The exported service name is `grafana-ai-gateway`. Internal producer identities
stay out of exported labels. At most 32 attribute sets per instrument are
retained across providers, including an overflow set. The shared overflow
bucket remembers up to 128 fingerprints per instrument until it expires.
A fingerprint match stays in overflow even after a slot opens. At capacity,
new combinations remain in overflow until that bucket expires. A schema fingerprint
rejects incompatible histogram boundaries.

The producer advances its baseline only after a successful transaction.
A definite rollback leaves observations in the SDK. On an ambiguous commit
it retries the same contribution and sequence before processing later changes.
After 30 minutes of uncertainty it abandons that increment to avoid replay
beyond the one-hour deduplication window. An abrupt termination can lose
uncommitted observations. Each destination holds at most 1,024 recent
producers and 1 MiB of encoded state.

Publication continues even after every recording provider for a stack exits. A
worker lists stored keys in pages and reserves a snapshot using store time.
Reservations are spaced by at least 29 seconds around a 30-second cadence. It
checks current authorization for that stack and matches the destination hash
before constructing a short-lived OTLP client. For a resident stack, the
publisher joins or starts a cache refresh so a confirmed denial revokes
affected bindings. A transient failure blocks that publication. Idle stacks
need no recording provider or cache slot. No transaction holds a lock during
discovery or OTLP.

A new series gets a zero one millisecond before its first cumulative sample.
Each export has its own three-second budget, subject to the scan deadline,
authority and lease checks. A failed zero blocks that snapshot. A failed
positive leaves the revision pending. Acknowledging an older snapshot leaves
concurrent increments pending. A later snapshot can recover totals but cannot
reconstruct sample timing. Delivered series expire after 15 idle minutes.
Pending revisions expire after 24 hours without changes. Once the last series
expires, the publisher suspends that destination without dropping
deduplication state. A new contribution reactivates it atomically. MySQL
records expire logically after one idle day. The store owner must schedule
bounded `Prune` calls for physical deletion.

The local authorization gate cancels in-flight work on revocation. It cannot
retract bytes already sent. Re-enabling the same destination can make retained
state eligible again. Coordinating an authorization generation across replicas
and measuring contention and write amplification remain rollout concerns.

#### Shard ownership

A shard is a contiguous range of the first byte of the destination hash.
MySQL uses the publication index to page through those ranges. Sharding
distributes publication work. Contributions to one hot destination still
serialize on its own row. A worker reads pages of 64 keys, with at most four
sends in flight. The memory store has one local publisher.

Provision both [customer_metric_state](../../ai-gateway/pkg/internal/customertelemetry/metricstore/mysql.go)
and [customer_metric_publishers](../../ai-gateway/pkg/internal/customertelemetry/metricstore/shards.go)
in the same dedicated schema. The Gateway does not run DDL. A single
coordination row holds the domain's shard count, live members and lease
tokens. The first writer or publisher establishes the count. Every replica
must use the same count. A mismatch stops shared work on that replica.
To change the count, drain the old domain before provisioning its replacement.
The aggregate format also changed from the early prototype. Use a fresh
schema for the first deployment.

Every 30 seconds, each publisher renews membership using database time.
Shards are assigned round-robin across sorted live member IDs. An incumbent
returns reassigned shards between cycles. A newcomer can then claim them.
A graceful shutdown attempts to release ownership. If the owner crashes,
its membership expires after 90 seconds from its last renewal. Takeover
requires a subsequent successful cycle and can take longer than the TTL.

Each assignment has a fresh token. The owner checks its token when reserving
and acknowledging a snapshot, and checks for sufficient time left before
each HTTP attempt, including retries. A lost lease stops new sends. An
unreachable database also prevents publication. No shard label reaches
the customer's metrics.

#### Reproduce the local experiment

Run from `ai-gateway/` with a local Docker socket and the two images already
present. The tests create disposable loopback-only containers. They use
synthetic stack settings and exercise the real Gateway delivery and OTLP
code in independent test processes.

```sh
docker pull mysql:8.4
docker pull grafana/mimir:3.2.7
METRICSTORE_TEST_MYSQL=1 GATEWAY_TEST_MIMIR=1 GATEWAY_TEST_SELF_HOSTED_METRICS=1 \
  go test -race -count=1 -timeout=4m -v -run '^TestE2E(MySQL|MetricAggregation|Gateway_.*MetricDefaults)$' \
  ./pkg/internal/customertelemetry/... ./pkg/internal/gateway
```

The test checks two concurrent bursts of 11 and 5 calls, followed by
replacement producers with 3 and 2 calls. A separate delivery runtime
publishes from storage without acquiring a recording provider or forcing
a collection. The Gateway test verifies that a synthetic BYOK inference
reaches OTLP through MySQL with only the DSN supplied for storage. The
self-hosted test waits for periodic collection and publication without
forcing a flush, then checks that the receiver has no customer spans. Inspect
raw counts, sums, buckets and series cardinality before comparing PromQL.
An `increase()` window ending after the last sample may extrapolate.

## Existing code versus deployed capabilities

The plugin backend serves three account paths through one selector and one
runtime. The access decision chooses the path from the route, the `access_mode`
and the verified token, not from a caller choosing a different model name:

- **Configured:** callers granted configured access use configured models and
  server-held provider credentials. In either mode this is an allowlisted
  internal service; in `self-hosted` mode it is also any verified user or
  service account. They cannot switch to request accounts.
- **BYOK:** in `cloud` mode, other verified identities get request-scoped
  access; the selector decodes the provider/model destination and credentials
  from the call-level `gateway.byok` controls, plus one destination per
  `gateway.models` selector. The [BYOK engine](../../ai-gateway/pkg/internal/byok/model.go)
  constructs one chain of request-local Anthropic, OpenAI, Vertex or Bedrock
  accounts. The selection carries the expected destination at each position,
  and the runtime checks the observed attempts against those destinations.
  Vertex uses `vertex/anthropic/<model>` for both requested and fallback
  selectors; attribution keeps `vertex`, `anthropic` and the bare model
  separate. BYOK never consults a catalog or falls back to an operator, saved
  catalog, or deployment identity. Direct accounts can use a listed custom
  endpoint. Each Vertex attempt uses the service-account key reconstructed
  from the typed request, never Application Default Credentials (ADC), with
  fixed Google OAuth and Vertex endpoints. Its token source belongs to that
  attempt, including its SSE lifetime; nothing key-bearing crosses requests.
  Bedrock signs with the selected request pair in its resolved region,
  to the native Runtime endpoint only.
- **Catalog:** on a `ModelCatalog`'s routes, any verified user, service account
  or service acting alone whose token covers the namespace gets catalog access,
  whatever the `access_mode`; Grafana's declared checks decide who may invoke.
  Catalog discovery keeps configured models and adds eligible qualified IDs
  from opted-in providers' listings when available. Listed IDs and aliases
  take precedence. Otherwise, use `instance/model` for direct providers or
  `instance/anthropic/model` for Vertex. An opted-in instance can serve an
  unblocked selector within the public ID bounds even when discovery does not
  list it. The selector uses only that catalog and the keys Grafana decrypted
  for the call. It checks the catalog again on every call, builds
  only the candidates the call's chain attempts, and refuses `gateway.byok`.
  It never reaches the configured catalog, server-held keys or request accounts.

See [service selection](../../ai-gateway/pkg/internal/service/selection.go)
and [authentication configuration](../guides/gateway-authentication.md).
`Decide` and `DecideCatalog` refuse a token whose namespace does not cover the
route namespace, so a caller cannot reach another namespace's account path. Source and synthetic
tests establish service wiring, not production network isolation or live-provider
acceptance.
Reusable middleware supports policy hooks, but this plugin backend does not install
every available SDK policy or an aggregate admission controller.

This walkthrough is grounded in the router, process composition, handler, and
catalog linked above. Useful regression evidence includes
[access decision tests](../../ai-gateway/pkg/internal/auth/access_test.go),
[configured fallback tests](../../ai-gateway/pkg/internal/service/fallback_acceptance_test.go),
and [stream lifecycle tests](../../ai-gateway/providerwire/v4/stream_test.go).
The [parity coverage map](../../test/conformance/PARITY.md) distinguishes client
protocol evidence, synthetic native-provider tests, and live-provider evidence.

The [registered upstream baseline](../../test/conformance/upstream.yaml) pins
the Vercel AI SDK Gateway client and provider contract. The upstream client
serializes model calls, forwards `providerOptions.gateway` routing controls
unchanged, and reads JSON or SSE. It establishes the client-facing protocol,
not Vercel's private hosted-service implementation or Grafana's routing policy.

---

← [How a request runs](architecture.md) · [Docs index](../README.md) · [Gateway glossary →](gateway-glossary.md)
