# Use the OpenAI Responses API with AI Gateway

The Gateway's Responses adapter lets a client that speaks the OpenAI Responses
API call a Gateway model. The Grafana App Platform owns authentication and the
public route. The adapter is a deliberate subset, described below. It has been
run with Codex `rust-v0.164.0`; see [Use Codex](#use-codex) for what that covers.

For a [stored stack catalog](../../ai-gateway/README.md#call-a-stored-catalog),
use a Grafana service-account token with model invoker access as the client API
key. Set the base URL to the catalog's prefix ending in `/v1`:

```text
https://<grafana-host>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>/modelcatalogs/<name>/v1
```

The SDK appends `/responses`. Use a catalog model ID or alias for `model`. For
the official Go client, keep a trailing slash in the base URL:

```go
client := openai.NewClient(
    option.WithBaseURL(baseURL + "/"),
    option.WithAPIKey(grafanaToken),
    option.WithMaxRetries(0),
)
result, err := client.Responses.New(ctx, responses.ResponseNewParams{
    Model: "configured-model-alias",
    Input: responses.ResponseNewParamsInputUnion{OfString: openai.String("Hello")},
    Store: openai.Bool(false),
})
```

Retries are disabled so one client request is distinct from the Gateway's
configured fallback attempts.

## Access

Catalog Responses uses only the named catalog's models and stored provider keys.
Editors and Admins have the model invoker grant (`modelcatalogs/responses`);
Viewers cannot invoke. Grafana Cloud does not yet store secure values for plugin
kinds, so this does not enable catalog Responses on deployed Grafana Cloud.

To use the operator catalog instead, set the base URL to
`.../namespaces/<namespace>/v1`. Self-hosted users and service accounts and
allowlisted internal services can call that route. Cloud-mode users and service
accounts get HTTP 400 there, because the adapter does not accept
request-scoped provider keys. See [Gateway authentication](gateway-authentication.md).

A caller's own token is used only to authenticate the call. It is never sent to
a provider.

## Required: `store: false`

OpenAI clients treat an absent `store` as `true` and then refer to earlier items
by ID. The Gateway keeps no response state, so it refuses a request unless it
sets `store` to `false`. The refusal is HTTP 400 with `param: "store"`. Send the
whole conversation in `input` on every turn instead of `previous_response_id`.

## Supported behavior

The adapter accepts these request fields: `model`, `input`, `stream`, `tools`,
`tool_choice`, `parallel_tool_calls`, `reasoning`, `text`, `max_output_tokens`,
`temperature`, `top_p`, `store`, `include` (only `reasoning.encrypted_content`),
`prompt_cache_key` and `client_metadata`. Any other field is a fixed HTTP 400,
never silently dropped.

- **Input:** a string, or a list of `message`, `function_call`,
  `function_call_output`, `reasoning` and `web_search_call` items. Message
  content can be `input_text`, `output_text` or `input_image`. A
  `web_search_call` item is dropped. A `reasoning` item is restored to the
  provider only when it carries a value this route issued for the same provider
  and model, and is dropped otherwise.
- **Tools:** `function` tools, and `namespace` tools that nest only `function`
  tools, with `tool_choice` of `auto`, `none`, `required` or a named top-level
  function. A namespaced function reaches the provider as one flat tool named
  `<namespace>__<name>` (shortened with a hash when that is too long or already
  taken), and a call to it comes back as a `function_call` with the original
  `namespace` and `name`. The hosted `web_search` tool is accepted and not
  forwarded: the model cannot search, and the Gateway counts each request that
  declared it in `grafana_ai_gateway_unsupported_client_features_total`.
  `custom` tools, a `namespace` that nests anything but `function` tools, and
  other tool types are refused.
- **Output:** text, function calls and reasoning summaries, with `usage`
  including cached and reasoning token details when the provider reports them.
  A tool call whose arguments are not a JSON object fails the response.
  When the provider returns reasoning with a signature or redacted data, the
  `reasoning` output item carries it in `encrypted_content`. The value is
  encrypted and signed with a Gateway key, so a caller cannot read it, build one
  or change one. It names the provider and model it came from, and the Gateway
  restores it only to that same provider and model on a later turn, ahead of the
  tool call it preceded. Any other value is dropped and counted as
  `reasoning_replay_dropped`. That includes a value from another key, reasoning
  that no tool call follows, and a value too large to issue (256 KiB).
  Set `reasoning_seal_key` (see [Settings](../../ai-gateway/README.md#settings))
  to a shared secret of at least 32 bytes on every replica. Without it, each
  process makes its own key, so a restart or another replica drops the replayed
  reasoning.
- **Streaming:** SSE events in OpenAI order, ending in `response.completed`,
  `response.incomplete` (length or content filter) or `response.failed`.
  A failure before the stream starts is an ordinary HTTP error. After it
  starts, a provider error ends the response without using any later finish
  reason or usage.

Provider error text never appears in a response body or event.

A request that moves tools into an `additional_tools` input item, the
Responses Lite mode some Codex model entries use, is refused with HTTP 400 and
code `unsupported_client_mode`. The refusal text is fixed and echoes nothing.

## Use Codex

Codex `rust-v0.164.0` completed these turns against the route with its default
tool set (including `web_search` and the `multi_agent_v1` namespace) on a model
name that is not in Codex's bundled catalog: a conversation turn, a shell call
with its continuation, a sub-agent spawn and wait through a namespaced tool, and
reasoning replay on a thinking model. The runs used Anthropic `claude-haiku-4-5`
and `claude-opus-4-5` through the plugin test host, not a deployed stack.

Add a provider block and select it. The `model` value is a catalog ID or alias
that Codex does not know:

```toml
model = "my-catalog-alias"
model_provider = "gateway"

[model_providers.gateway]
name = "AI Gateway"
base_url = "https://<grafana-host>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>/modelcatalogs/<name>/v1"
env_key = "GATEWAY_TOKEN"
wire_api = "responses"
```

Codex prints a warning that it has no metadata for that model and uses defaults.
Keep it that way. A model name that matches a Codex catalog entry makes Codex
send its file editing tool `apply_patch` as a `custom` tool, which the route
refuses, and some entries use the `additional_tools` mode above. Edits through
the shell tool work. `model_catalog_json` can replace the bundled catalog
entries if you want Codex metadata for your own name.

Limits of this support:

- `web_search` does nothing. The Gateway removes the tool, so the model never
  sees it and no search runs. Set `web_search = "disabled"` in the Codex config
  to stop sending it.
- `apply_patch` and Responses Lite models are not supported.
- Only text and `input_image` messages, function tools and reasoning are
  carried. Other Codex features, for example compaction and remote tasks, were
  not run.
- Only Anthropic models were run. OpenAI, Bedrock and OpenAI-compatible targets
  have codec and unit coverage but no Codex run. A reasoning item replayed to a
  different model, for example after a fallback, is dropped.
- Changing `reasoning_seal_key` makes earlier reasoning values unusable. The
  next request drops them and counts the drop, and the conversation continues
  without that reasoning.
- The run is a manual check, not part of default CI. `mise run
  test-codex-responses` repeats it when you have the pinned Codex binary and a
  provider key.

## Limits and resending

On Grafana 13.4 and later the Responses routes are marked long running, so
Grafana does not end them at its 60-second route timeout. The Gateway's own
`inference_request_budget` and any shorter incoming deadline still apply, and
older Grafana versions keep the 60-second timeout. When a deadline passes or the
caller cancels mid-stream, the stream can end without a terminal event. A client
may then resend the request, and the Gateway does not prevent that. Because the
Gateway holds no state, a resend repeats the whole turn, including any tool
calls the model chose.

---

[Prev: OpenAI Chat Completions](openai-chat-completions.md) · [Docs index](../README.md) · [Next: Anthropic Messages](anthropic-messages.md)
