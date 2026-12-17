# Use the OpenAI Responses API with AI Gateway

The Gateway's Responses adapter lets a client that speaks the OpenAI Responses
API call a Gateway model. The Grafana App Platform owns authentication and the
public route. The adapter is a deliberate subset, described below, and the
Gateway has not yet claimed compatibility with any specific client such as Codex.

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
  `function_call_output` and `reasoning` items. Message content can be
  `input_text`, `output_text` or `input_image`. Reasoning items from earlier
  turns are validated and dropped, not replayed to the provider.
- **Tools:** `function` tools only, with `tool_choice` of `auto`, `none`,
  `required` or a named function. Custom and hosted tools such as `web_search`
  are refused.
- **Output:** text, function calls and reasoning summaries, with `usage`
  including cached and reasoning token details when the provider reports them.
  An undeclared tool call fails without adding a function item to the stream.
  A tool call whose arguments are not a JSON object fails the response.
- **Streaming:** SSE events in OpenAI order, ending in `response.completed`,
  `response.incomplete` (length or content filter) or `response.failed`.
  A failure before the stream starts is an ordinary HTTP error. After it
  starts, a provider error ends the response without using any later finish
  reason or usage.

Provider error text never appears in a response body or event.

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
