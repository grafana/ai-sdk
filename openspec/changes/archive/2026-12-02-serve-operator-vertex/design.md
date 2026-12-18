## Context

The registered Vercel reference is
`71aa4dd03a840c9a98bc7426402a96fb9fe147c2` (Gateway `4.0.157`, Anthropic
`4.0.111`, Google Vertex `5.0.149`). The
[Vertex adapter at that commit](https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.ts)
uses Anthropic Messages semantics but rewrites the host, model path and
version. The offline Go/TypeScript Vertex differential is provider-level
evidence; it does not test Gateway routing or live Google acceptance.
The checked-in Go provider uses
[anthropic-sdk-go v2.15.0](https://github.com/anthropics/anthropic-sdk-go/blob/v2.15.0/vertex/vertex.go)
for the same transport shape.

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
    primary: {provider: vertex-primary, publisher: anthropic, model: claude-sonnet-4-6}
    fallback:
      - {provider: vertex-secondary, publisher: anthropic, model: claude-sonnet-4-6}
```

The Vertex connection does not select a publisher. Each primary and fallback
chooses the exact `anthropic` publisher explicitly, before credentials are
resolved. The adapter receives only the bare `model`; aliases and `vertex`
routing controls are unchanged. ProviderWire exposes the authorized publisher
as a separate candidate and attempt field. The Go Grafana client and TS
configured discovery helper keep it; the registered stock TS client does not
preserve the Gateway-specific `gateway` extension.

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
  the native model factory in `pkg/internal/nativemodel`.
  Select the SDK's explicit-key or ADC constructor from the validated enum;
  use `WithHTTPClient` at construction and `WithMaxRetries(0)`. A request
  option that installs an HTTP client after Vertex auth would replace the
  authorized client.
- Use the existing bounded outbound model transport and zero SDK retries.
  Explicit-key OAuth uses that client with the SDK's independent exchange
  deadline and Gateway lifetime, including while reading a token response
  body. Do not add a client-wide timeout to inference streams. Startup may
  resolve ADC but does not mint a token or invoke a model as a readiness test.
- All callers can stop waiting at cancellation or the applicable deadline.
  Canceling a caller does not cancel a refresh shared with another caller.
  Provider-owned ADC work (including metadata-backed credentials) may
  outlast the wait deadline. The SDK holds that model's only refresh slot
  until the source returns; it can remain unavailable until then. Do not
  start a replacement, promise a process-wide cap or restrict deployment
  credential types. Pass the attempt context to inference. An alias reuses
  a constructed candidate; SDK caching does not imply sharing across model
  IDs, even under one named operator instance.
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
- Before either unary or stream setup returns to routing, project only the
  SDK-identified credential-stage failure to a fixed safe error or a context
  outcome. Do not retain the original cause or pass it into either fallback
  error field. Keep existing retry and attribution rules. Leave native
  inference errors, responses, warnings and caller metadata on their
  existing paths. No matching on error strings or payload values.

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
