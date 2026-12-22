# Use official OpenAI clients with AI Gateway

The Gateway's Chat Completions adapter lets an existing OpenAI client call a
Gateway model. The Grafana App Platform owns authentication and the public
route. For a [stored stack catalog](../../ai-gateway/README.md#call-a-stored-catalog),
use a Grafana service-account token with model invoker access as the client API
key. Set the base URL to the catalog's prefix ending in `/v1`:

```text
https://<grafana-host>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>/modelcatalogs/<name>/v1
```

The SDK appends `/chat/completions`. Use a catalog model ID or alias for
`model`. For the official Go client, retain a trailing slash in the base URL:

```go
client := openai.NewClient(
    option.WithBaseURL(baseURL + "/"),
    option.WithAPIKey(grafanaToken),
    option.WithMaxRetries(0),
)
result, err := client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
    Model: "configured-model-alias",
    Messages: []openai.ChatCompletionMessageParamUnion{openai.UserMessage("Hello")},
})
```

For server-side TypeScript:

```typescript
import OpenAI from "openai";

const client = new OpenAI({ baseURL, apiKey: grafanaToken, maxRetries: 0 });
const result = await client.chat.completions.create({
  model: "configured-model-alias",
  messages: [{ role: "user", content: "Hello" }],
});
```

Retries are disabled in these examples so callers can distinguish one client
request from the Gateway's configured fallback attempts. Choose any client
retry policy with the application's side effects and overall deadline in mind.

## List models

Use the same catalog base URL and credentials with `client.Models.List(ctx)`
in Go or `client.models.list()` in TypeScript. With no `anthropic-version`
header, `GET v1/models` returns the OpenAI list format:

```json
{
  "object": "list",
  "data": [
    {
      "id": "team-model",
      "object": "model",
      "created": 0,
      "owned_by": "grafana-ai-gateway"
    }
  ]
}
```

The list contains configured IDs, aliases, and qualified IDs from providers
that serve unlisted models when their inventory is available. Entries are
sorted by ID. The route does not paginate OpenAI results or use query parameters.
`created: 0` means the Gateway does not know the creation time, and `owned_by`
names the Gateway, not the upstream provider. Listing is supported only on
catalog routes and uses the same access check as catalog discovery. Listing
errors produced by the plugin retain the route's existing Anthropic error
format; use the HTTP status to handle them.

## Access and supported behavior

Catalog Chat uses only the named catalog's models and stored provider keys.
Editors and Admins have the model invoker grant; Viewers cannot invoke. The
catalog route works in either Gateway access mode when the platform supplies the
catalog and decrypted keys. Grafana Cloud does not yet store secure values for
plugin kinds, so this does not enable catalog Chat on deployed Grafana Cloud.

To use the operator catalog instead, set the base URL to
`.../namespaces/<namespace>/v1`. Self-hosted users and service accounts and
allowlisted internal services in either mode can call that namespace route.
Cloud-mode users and service accounts get HTTP 400 on the namespace route
because Chat does not accept request-scoped provider keys (BYOK).
Internal service access tokens use `X-Access-Token` without an `Authorization`
header. See [Gateway authentication](gateway-authentication.md) for credentials.

The adapter supports text, client-executed function tools, tool-result
continuations, JSON output, and streaming for one choice. It does not execute
functions, persist conversations, or provide files or hosted tools. Use the
canonical field names emitted by the current clients. Unsupported request fields
fail before model invocation. An undeclared tool returned by the provider fails
without streaming a tool delta for that call. The adapter supplies a call-scoped
translator to the shared execution runtime.
Caller values, including explicit zero, take precedence. Enabled
[tenant defaults](gateway-stack-defaults.md) fill omitted or null settings and
prepend default instructions only if the caller supplied no system message.
An explicit valid stop sequence wins; an empty stop list is not accepted on
Chat. The adapter applies Chat-specific defaults such as `store: false` and
omitted function strictness separately to each native fallback candidate,
without overwriting the resolved prompt or settings. These Chat defaults do
not change ProviderWire requests. [Operator Bedrock routes](../../ai-gateway/README.md#configure-an-operator-bedrock-model)
use the Converse model's supported tool and output behavior. Chat sends no
OpenAI storage or strict-output provider switches to Bedrock. Explicit
parallel-tool settings use the supported Claude mapping where applicable.
Use ProviderWire V4 for Bedrock-specific options and reasoning continuation.

For OpenAI-compatible backends, send either `max_tokens` or
`max_completion_tokens`. Each compatible backend receives the effective limit as
`max_tokens` by default. Set `useMaxCompletionTokens: true` on a provider
that requires `max_completion_tokens`. The setting applies to both unary and
streaming calls, including fallback attempts.

Structured response and function schemas support self-contained JSON Schema,
including local references and unions produced by SDK helpers such as
`zodResponseFormat`. Schema compilation never loads external files or URLs.
Omitting function parameters declares a function with an empty parameter list.

Response IDs and model names describe the selected native response. Streaming
identity is frozen once public content starts. Late native metadata and warnings
can appear in the `grafana` extension on individual chunks. SDK accumulators may
omit those extensions, so inspect individual chunks when they matter. Chat does
not include the per-call execution overview returned by ProviderWire.

Empty completions are valid. A token limit or content filter can leave function
arguments incomplete: inspect `finish_reason` before parsing or executing a tool
call. Successful complete strict tool calls remain schema-validated.

For a completed unary tool call, a blank provider argument string becomes
`"{}"`. The Go OpenAI-compatible provider also decodes omitted or `null`
backend arguments as an empty string, so those calls can return `"{}"`, subject
to strict schema validation. Malformed nonblank arguments are rejected on
completion.

For streaming tool calls, the adapter emits `"{}"` once when an empty final
argument string follows a start and end with no argument bytes. Nonempty
malformed streamed arguments are not repaired. This normalization applies to
Gateway output, not direct provider results.

## Streaming and failures

Use `Chat.Completions.NewStreaming` in Go or `stream: true` in TypeScript.
Request `stream_options.include_usage` to receive the final usage chunk, which
has no choices. Consume through the normal end of the stream. Cancel the request
context or abort the TypeScript stream when the caller stops consuming it.

Fallback can select another configured provider before the first public effect.
There is no replay after public content has started. The platform owns request
body admission and route deadlines; the Gateway owns the shared inference
budget, native transport, stream idle detection and bounded draining. The
Gateway flushes SSE headers once setup succeeds, before the first event. Structured output and tool arguments
need retained content for final validation, so streaming is not a claim of
constant memory consumption.

Errors produced inside the adapter use Chat error envelopes. Authentication,
undeclared-route, admission, or deadline failures produced before the plugin
can use platform error documents. Handle the HTTP status as well as the SDK
error type; do not assume every platform failure has an OpenAI error code.
Grafana can refuse catalog access with 403 or report a missing catalog with 404
before the call reaches the plugin. A saved catalog that the plugin cannot
use (for example, when a decrypted key is missing) returns a fixed 424 Chat
error. A Gateway extension can deny a call (403) or fail closed (503) before
stream setup; after output starts, it can end the stream with an in-band
Chat error instead of `[DONE]`.

## Verify the client contract

On Linux, run `mise run test-openai-chat-completions-adapter` from the repository
root. The harness builds the candidate plugin and runs it through
`test/platformhost/cmd/plugin-host`, using signed host delegation and a test
service account. It exercises the pinned OpenAI Go v4 and JavaScript clients
against deterministic, synthetic provider fixtures. The ordinary Gateway binary
uses `SSL_CERT_FILE` to trust the fixture CA; it does not bypass TLS verification.

The suite covers unary and streaming text, tools and continuations, native
identity, usage, strictness/defaults, fallback, SDK errors, cancellation and
access policy. The Go harness also calls a stored catalog in both Gateway
access modes. This is not deployed Grafana or live-provider evidence. The
pinned Grafana Playwright suite separately checks route mounting, catalog
permissions and stored key use.

---

[Prev: Gateway authentication](gateway-authentication.md) · [Docs index](../README.md) · [Next: Use the OpenAI Responses API](openai-responses.md)
