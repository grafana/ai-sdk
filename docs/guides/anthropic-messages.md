# Use Anthropic clients and Claude Code with AI Gateway

The Gateway's Messages adapter lets an Anthropic client call a configured
Gateway model. The adapter serves text, client-executed tools, tool-result
continuations and streaming. It accepts some Anthropic settings, such as
thinking and cache control, without applying them. The
[limitations](#what-is-accepted-and-not-applied) section lists each one.
Do not treat the route as Claude Code compatible until those fields are applied
and a compatibility pass is recorded.

## Base URL and credentials

Use a stored catalog's API prefix as the Anthropic base URL. The client appends
`/v1/messages`:

```text
https://<grafana-host>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>/modelcatalogs/<catalog>
```

Send a Grafana service-account token as a **bearer token**. The Grafana platform
authenticates the request before the plugin runs and rejects `x-api-key` with
HTTP 403, so an Anthropic client's default API-key option does not work. Use the
client's bearer or auth-token option instead. The token is never used as, or
forwarded as, a provider credential; provider keys come from the Gateway's
configuration. Catalog callers need `get` access to the catalog and its
`messages` subresource. The `aigateway:modelinvoker` role, bound to Editor,
grants both. Calls use only the named catalog's models and keys.

For the operator-configured catalog, omit `/modelcatalogs/<catalog>` from the
base URL. That namespace route keeps the Cloud restrictions on user and
service-account callers described in the
[Chat Completions guide](openai-chat-completions.md#access-and-supported-behavior).
See [Gateway authentication](gateway-authentication.md) for the credential
contract.

The `model` field takes a catalog model ID or alias. The response reports the
canonical ID.

## Claude Code

For a guided setup and key management in Grafana, see
[Connect a coding agent](connect-coding-agents.md) (Preview).

```bash
export ANTHROPIC_BASE_URL="https://<grafana-host>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>/modelcatalogs/<catalog>"
export ANTHROPIC_AUTH_TOKEN="<grafana service-account token>"
export ANTHROPIC_MODEL="<catalog alias>"
claude
```

Claude Code also sends requests for its smaller background model. Point that at a
catalog alias too (Claude Code documents `ANTHROPIC_DEFAULT_HAIKU_MODEL` for it),
or those calls fail with a 404 for an unknown model. Claude Code appends
`?beta=true` and sends `anthropic-beta` headers. Only the fine-grained tool
streaming beta affects how the adapter sends tools to Anthropic.

Evidence so far: Claude Code 2.1.326 completed a multi-turn read-and-edit task
through a local Gateway against a live Anthropic model, with every
`POST v1/messages` call returning 200. That was one manual session, not an
automated test.

### List the catalog's models in `/model`

Set `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1` and Claude Code adds the
catalog's models to its `/model` picker:

```bash
export CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1
```

At startup Claude Code calls `GET <base URL>/v1/models?limit=1000` with a
3-second default timeout, and treats any redirect as a failure. The catalog route
answers that request directly and does not redirect it. The Gateway bounds its own
provider listing at two seconds and serves cached inventory first; Grafana's
latency is outside that bound. Use the base URL exactly as shown above: a trailing
slash makes the request path non-canonical, and the HTTP server can redirect it.
These points decide what the picker shows:

- Claude Code keeps only entries whose `id` contains `claude` or `anthropic`,
  ignoring case, and ignores the rest. The Gateway filters nothing, so give the
  catalog models, or their aliases, such IDs.
- The entry for a model's canonical ID shows the model's name. An alias entry
  shows its own ID as its name, so Claude Code can use its own name for an ID it
  recognizes. Both carry the model's description.
- Leave `ANTHROPIC_API_KEY` empty or unset and authenticate with `ANTHROPIC_AUTH_TOKEN`.
  Claude Code sends a resolved API key in `x-api-key`, and a credential from
  `apiKeyHelper` in both headers. The platform refuses `x-api-key`, as it does for
  messages, so a discovery request that carries it fails.
- Claude Code asks for `limit=1000`. A catalog can serve up to 1,024 IDs, aliases
  included, and Claude Code's documentation does not say that it follows
  `has_more`, so IDs past the first 1,000 in ID order might not reach the picker.

If the request fails or times out, Claude Code falls back to its cached list or
its built-in models. The models are listed only through a catalog URL: the
namespace routes do not serve `v1/models`.

Evidence so far: the response format and paging are tested with the official
Anthropic Go client, and the route with mounted tests and an end-to-end test
through Grafana's declared access checks. Stock Claude Code has not yet listed a
catalog's models in `/model` against Grafana; that proof is tracked in
[#1119](https://github.com/grafana/ai-sdk/issues/1119).

## Official Go client

```go
client := anthropic.NewClient(
    option.WithBaseURL(baseURL),
    option.WithAuthToken(grafanaToken),
    option.WithMaxRetries(0),
)
msg, err := client.Messages.New(ctx, anthropic.MessageNewParams{
    Model:     "configured-model-alias",
    MaxTokens: 1024,
    Messages: []anthropic.MessageParam{
        anthropic.NewUserMessage(anthropic.NewTextBlock("Hello")),
    },
})
```

Retries are disabled so callers can tell one client request from the Gateway's
configured fallback attempts.

## What is supported

- `model`, `max_tokens` (required, positive) and `messages`.
- System text as a string or text blocks. A `system`-role message after the first
  message stays at its position. Each nonempty system text block becomes a
  separate system message.
- User and assistant turns as a string or content blocks: `text`, `tool_use` and
  `tool_result`. Multiple text blocks within a tool result are joined with
  newlines.
- Client function tools, `tool_choice` (`auto`, `any`, `tool`, `none`),
  `stop_sequences`, `temperature`, `top_p`, `top_k` and `stream`.
- On streaming requests to Anthropic, set `eager_input_streaming: true` on a
  tool to receive its arguments as they are generated. By default the adapter
  omits this field. The `fine-grained-tool-streaming-2025-05-14` token in
  `anthropic-beta` opts in all tools except those explicitly set to `false`.
  The adapter does not forward the header. Unary calls and other targets
  ignore this setting.
- `disable_parallel_tool_use`, applied per target: Anthropic's own option,
  the supported Claude mapping on Bedrock, and the inverse of
  `parallelToolCalls` or `parallel_tool_calls` for OpenAI and OpenAI-compatible
  targets.
- `output_config.effort` (`low`, `medium`, `high`, `xhigh`, `max`), forwarded
  unchanged only to Anthropic Messages targets. It does not enable thinking.
  Bedrock Converse, OpenAI Responses and OpenAI-compatible targets ignore this
  inbound field and retain any existing provider effort option, including on
  fallback attempts.
  Anthropic models can reject unsupported effort levels with HTTP 400; that
  non-retryable error stops fallback. Choose a model that supports the requested
  level. Cross-provider effort handling is deferred to
  [#427](https://github.com/grafana/ai-sdk/issues/427).
- Unary messages and SSE with text and tool-use blocks, stop reasons and
  provider-reported usage, including cache read and creation tokens. Parallel
  tool inputs keep separate block indexes, including interleaved arguments.
- Stop reasons: `end_turn`, `tool_use`, `max_tokens`, `pause_turn`,
  `stop_sequence` and `refusal`. Provider content-filter finishes map to
  `refusal` and complete normally, without an upstream error.
- OpenAI and OpenAI-compatible targets receive `store: false`, including on
  fallback attempts.

The Gateway runs no tools. It returns `tool_use` blocks and the client executes
them. On a completed unary tool call, a blank provider argument string becomes
`input: {}`. The Go OpenAI-compatible provider also decodes omitted or `null`
backend arguments as an empty string, so those calls can return `input: {}` too.
Missing input at the provider-result boundary, malformed nonblank input, and
blank input on a partial result are not repaired.

[Operator Bedrock routes](../../ai-gateway/README.md#configure-an-operator-bedrock-model)
support this same mapped subset in unary and streaming mode. Messages does not
send or replay Bedrock reasoning signatures; use ProviderWire V4 for those.

## What is accepted and not applied

The adapter accepts these and does nothing with them. The request succeeds; the
provider call does not carry them:

- `cache_control` on the request, system blocks, content blocks and tools:
  ignored. No cache breakpoints reach the provider.
- `thinking`: ignored. The model is not asked to think.
- `thinking` and `redacted_thinking` blocks in history: dropped.
- `context_management`: ignored.
- `output_config` fields other than `effort`: ignored.
- `metadata`, including `user_id`, and `service_tier`: ignored.
- `anthropic-version`, `?beta=true` and all `anthropic-beta` tokens except
  `fine-grained-tool-streaming-2025-05-14` on Messages requests.

Responses never contain thinking blocks. `stop_sequence` is reported when the
provider identifies which caller-supplied sequence ended the turn. Otherwise,
it is `null`.

## Model list

With an `anthropic-version` header, `GET v1/models` on a catalog URL returns the
IDs the catalog serves, including aliases, in Anthropic's
[List Models API](https://platform.claude.com/docs/en/api/models/list) format.
Official Anthropic SDKs and Claude Code send this header. It lists
the IDs the catalog's `config` route lists, plus one entry for each alias, with
the same budgets: configured models always, and qualified IDs from providers that
serve unlisted models when their inventory is available. It shares `config`'s
inventory cache, so the two routes do not double the provider requests. A caller
needs `get` on the catalog and its `config` subresource, which the
`aigateway:modelinvoker` role grants.

```json
{
  "data": [
    {
      "id": "team-model",
      "type": "model",
      "display_name": "Team model",
      "description": "Shared by the team",
      "created_at": "1970-01-01T00:00:00Z",
      "lifecycle": "active",
      "capabilities": null,
      "line": null,
      "max_input_tokens": null,
      "max_tokens": null,
      "deprecated_at": null,
      "retires_at": null
    }
  ],
  "first_id": "team-model",
  "has_more": false,
  "last_id": "team-model"
}
```

The request accepts `limit` (1 to 1000, default 20), `after_id` and `before_id`.
Entries are in ascending ID order. `first_id` and `last_id` name the first and
last entry of the page, and `has_more` says whether entries remain in the
direction asked for, so the official Anthropic clients page through the list
unchanged. Each alias is an entry of its own. An invalid `limit`, both cursors
together, or an unparsable query returns a fixed `invalid_request_error`. A
stored catalog that fails its checks returns `424`, as `config` does. An
empty catalog returns an empty `data` array. Errors use the fixed Anthropic error
document, with no `request_id`. Grafana answers for a missing catalog or a caller
without access in its own format, before the plugin runs.

The Gateway does not hold what Anthropic's API reports for its own models, so the
list differs from it in these ways:

| Anthropic's List Models API | This route |
| --- | --- |
| Newest models first | Ascending ID order, so cursors stay valid when the catalog changes |
| Release date, capabilities, token limits, line and retirement dates | `created_at` is the epoch the API allows for an unknown date, `lifecycle` is `active` and the rest are `null` |
| `lifecycle` filter | Ignored, so a `retired` filter still returns the `active` entries |
| Cursors are model IDs | Also model IDs, compared in ID order, so a cursor that left the list still positions the page. Anthropic's handling of an unknown cursor is unverified |
| Out-of-range `limit` | Rejected with `400`. Anthropic's handling is unverified |
| `anthropic-version` and `anthropic-workspace-id` headers | The presence of `anthropic-version` selects Anthropic format; its value and `anthropic-workspace-id` are ignored |
| No `description` | `description` is added when the catalog model has one; Claude Code shows it |
| Aliases are not separate models | Each alias is an entry of its own |
| Errors can carry a `request_id` | Fixed error documents without one |

Without `anthropic-version`, the same route returns the
[OpenAI model list](openai-chat-completions.md#list-models).

## What is refused

These fail with a fixed `invalid_request_error` before any model is called:
image and document blocks, server or built-in tools, and unknown content block
types or tool-choice types. `POST v1/messages/count_tokens` is not served, and
neither are the batch endpoints or a single-model lookup. Model listing is served
only on catalog routes.

## Errors

Failures return `{"type":"error","error":{"type":...,"message":...}}` with a
fixed message and no provider text. If the Gateway's inference budget expires
before stream setup completes, the adapter returns HTTP 504 with
`timeout_error`. After setup succeeds it flushes SSE headers before the first
event. A failure after that ends the stream with an `error` event and no
`message_stop`. Failures the platform
produces before the plugin runs, such as a rejected `x-api-key`, use the
platform's own format.

---

[Prev: Use the OpenAI Responses API](openai-responses.md) · [Docs index](../README.md) · [Next: Gateway architecture](../concepts/gateway-architecture.md)
