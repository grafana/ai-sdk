## Context

Reviewed base: `24f02480`. The registered Vercel reference is
`0411a13df36b20bf6c67c82c1056e99d0e48257b` (Gateway `4.0.156`, Anthropic
`4.0.110`). The
[Vertex adapter at that commit](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.ts)
is supporting source evidence, not a separately registered package. It uses
Anthropic Messages semantics but rewrites the host, model path and version.
The checked-in Go provider uses
[anthropic-sdk-go v2.15.0](https://github.com/anthropics/anthropic-sdk-go/blob/v2.15.0/vertex/vertex.go)
for the same transport shape. Read the refreshed SDK head before implementing.

## Operator contract

Example `GF_PLUGIN_MODEL_CATALOG`:

```yaml
providers:
  vertex-primary:
    type: vertex
    project: example-inference-project
    location: us-east5
    auth: service-account
    serviceAccountKeyEnv: VERTEX_PRIMARY_KEY
  vertex-secondary:
    type: vertex
    project: example-fallback-project
    location: global
    auth: deployment-identity
models:
  assistant-main:
    name: Assistant
    aliases: [assistant]
    primary: {provider: vertex-primary, model: claude-sonnet-4-6}
    fallback:
      - {provider: vertex-secondary, model: claude-sonnet-4-6}
```

Use an explicit enum, not two booleans or a fallback on a missing key. The
operator installs ADC for deployment mode (for example, workload identity);
the operator controls which ambient ADC source wins. A request cannot select
an ADC source, key, quota project or endpoint. Explicit key mode neither looks
up ADC nor accepts other Google credential types. Reuse SDK key validation.
Pin the key-flow token endpoint to `https://oauth2.googleapis.com/token`,
including where the key omits its token URI; reject a different URI rather
than silently honoring it. Do not apply this restriction to platform-managed
ADC sources such as workload identity federation. Startup errors must not
print key documents or raw credential-loading errors.

Use operator-only validation in `pkg/internal/config/file.go`. Keep
`ValidateShape` for saved catalogs unchanged in capability. Dispatch secret
resolution and construction by known provider type: `anthropic`, `openai`
and `openai-compatible` still require `apiKeyEnv` and its resolved value;
Vertex follows only its auth mode. Do not route unknown types through a
keyless default. Validate shape before looking up secrets; validate all
declared key material before readiness, even for unused providers. Reuse SDK
validation rather than parsing private keys in Gateway. Validate project and model
as safe resource path segments, location as a single DNS label. Leave model
resolution to the provider; do not turn its curated IDs into an allowlist.
Use only the built-in Vertex HTTPS endpoints (regional, global, or US/EU
multi-region). No `baseURL` or inline key.

## Construction and execution

- Resolve startup configuration in `pkg/internal/gateway/gateway.go` and use
  the native model factory in `pkg/internal/nativemodel/model.go`.
  Select the SDK's explicit-key or ADC constructor from the validated enum;
  use `WithHTTPClient` at construction and `WithMaxRetries(0)`. A request
  option that installs an HTTP client after Vertex auth would replace the
  authorized client.
- Use the existing bounded outbound model transport; keep its redirect,
  dial, TLS, response-header and body policies. Bound token exchange/refresh
  as non-streaming work under the existing request/provider resource policy,
  with a total bound, not just a header timeout. A client-wide timeout would
  also cap inference streams. ADC backed by the Google metadata server uses
  its own client; distinguish that path from key-based OAuth in evidence and
  documentation. Startup may resolve ADC but does not need to mint a token or
  make an inference call as a readiness test.
- Keep durable token sources with their account and Gateway lifecycle, not a
  startup deadline that expires after construction or a first caller's
  context. Pass the actual attempt context to model I/O. The pinned
  [OAuth transport](https://github.com/golang/oauth2/blob/v0.38.0/transport.go)
  calls `Token()` without an attempt context. Verify the refreshed SDK under
  a blocked cold/expired refresh: enforce the call's wait budget, bound any
  outstanding refresh separately and prevent a canceled attempt from sending
  inference after it returns. Do not promise that canceling one caller
  interrupts a shared in-flight refresh. An alias reuses its constructed
  candidate; the existing SDK caches tokens per constructed model, not
  across all models of a named instance. Verify counts without relying on
  sharing across model IDs. If the SDK cannot meet the budget, review the
  dependency before proceeding; do not add a second OAuth implementation in
  Gateway.
- Place the candidate in `pkg/internal/service/catalog.go`, with
  `execution.TargetAnthropic` for the existing per-attempt ingress
  translators. This target describes request translation, not direct
  Anthropic authorization or features. Keep the existing `service.NewSelector`,
  configured routing/fallback, limits, diagnostics, extensions and one logical
  observation chain. The native `anthropic.vertex` provider identity, the
  `anthropic` options/metadata namespace, and the `vertex` routing/discovery
  slug serve different purposes. Discovery uses the existing candidate
  projection; project and location are not new discovery fields, not
  globally treated as secrets. Ordinary responses and attempt evidence
  keep their existing native/actual identity semantics.
- Reuse Gateway native policy at its existing scopes, with a narrow Vertex
  disposition. The shared Anthropic validator cannot be used unchanged:
  it can refuse active `fallbacks` before the Vertex adapter can issue its
  unsupported-feature warning and omit the field. Keep the native warning
  and ignore path for request-time `fallbacks` and tool changes where the
  provider already does that. Configuring `serverFallbacks` or `skills` on a
  Vertex candidate is invalid. Keep configured-container protections on
  consumed IDs and skills. Do not build a new tool or beta list; unchanged
  mapper/provider validation still applies.
- Refuse caller-provided `X-Goog-Api-Key` and `X-Goog-User-Project`
  case-insensitively on the Vertex attempt, not globally. The existing
  header policy blocks `Authorization`, but not these names, and
  `providers/anthropic/model.go` applies call headers to native requests.
  [Google's HTTP system parameters](https://cloud.google.com/apis/docs/system-parameters)
  define the former as a credential and the latter as a caller-selected
  quota/billing project (subject to permission). These are account controls,
  unlike ordinary labels. Prove the headers cannot reach the selected
  Vertex transport, and pair with a harmless header and a non-Vertex
  regression. Do not claim live Google acceptance of any specific header.
- Keep OAuth token exchange response bodies and credentials out of host-produced
  failure diagnostics, private attempt capture, logs and metrics. Keep
  existing error and retry classifications. This does not change the
  projection of native inference responses, warnings or caller-owned
  request metadata.

## Pinned behavior and limits

Use canonical `anthropic` options on ProviderWire without reinterpreting
unconsumed data. The pinned TypeScript adapter also reads a `googleVertex`
override with a legacy `vertex` fallback for shared options and has a
Vertex-specific `vertex.labels` header transform. These are missing at the Go
provider layer; do not replace them with Gateway aliases or header synthesis.
Go retains its existing model-gated native JSON output (registered difference
from the TypeScript explicit opt-in); Google's organization policy can still
deny it. Neither Vertex adapter grants direct Anthropic strict tool schemas.
Messages and Chat retain their existing accepted and ignored fields; prove
Messages effort/parallel-tool mapping and Chat parallel-tool mapping on the
Vertex wire. This change claims Gateway workflow coverage, not a certification
of Vertex features per model, location or account.

## Evidence and coordination

Extend `test/platformhost` and the existing native CONNECT test harness only
as needed to reach fake Vertex and OAuth authorities over test TLS. Generate
two distinct dummy keys; configure one as explicit and one as hermetic ADC in
the plugin child. The fake token endpoint checks the signed identity and
returns distinct bearer sentinels. A fail-closed proxy must reject unexpected
authorities; never let tests consult live credentials or metadata. Pin client
versions to the registered baseline. Assert actual native targets and attempt
counts rather than only success at ingress. Keep these synthetic tests out of
recorded or upstream conformance fixtures.

Bedrock may touch the provider shape, candidate construction switch,
documentation and native test infrastructure. Keep Vertex changes additive and
local; coordinate shared lines before edits. Do not wait for Bedrock or extract
shared provider policy until both consumers need it.
