# OpenAI

Use the OpenAI provider for OpenAI's Responses API. Choose it over the
OpenAI-compatible provider when you need Responses features such as native
reasoning, conversation continuation, built-in tools, and citations.

## Install

```bash
go get github.com/grafana/ai-sdk/providers/openai
```

## Create a model

```go
model := openai.NewResponses(
	os.Getenv("OPENAI_API_KEY"),
	"gpt-5",
)
```

Continue with [Generate text from Go](../getting-started/backend-only.md) or
[Full-stack chat](../getting-started/full-stack-chat.md). The same model also
works with tools, structured output, middleware, and Agents.

## Rotate an API key without rebuilding the model

Use [`NewResponsesWithAPIKeyFunc`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai#NewResponsesWithAPIKeyFunc)
when your application owns key rotation. Pass a callback that returns the
current key and honors the supplied context. The model calls it before every
attempt, including retries, and stops without sending the request if the
callback fails or returns an empty key. The callback supplies the request's
Authorization header.

## Reuse Responses in a provider integration

Provider packages whose APIs implement OpenAI Responses semantics can call
`NewResponsesWithClient` with a preconfigured official OpenAI SDK client. The
model preserves the client's endpoint, authentication, headers, retries, and
transport. Set the integrating provider's model identity with
`WithProviderName`; for a custom identity this changes `Provider()` while
resolving the Responses metadata namespace once when the model is constructed.
Identities containing `"azure"` use the `"azure"` namespace; other custom
identities use `"openai"`. Empty names are ignored so optional configuration
cannot erase the default `"openai"` identity.

This is a composition seam, not a generic endpoint authentication feature. The
integrating provider owns its client configuration and policy. Import the v4
OpenAI Go SDK when supplying a client or raw request options; v3 types are not
interchangeable. Authenticated OpenAI requests require HTTPS by default. Use a
trusted TLS endpoint for custom backends and tests. OpenAI-specific
call options and response metadata remain under that stable `"openai"` or
`"azure"` provider-options key because request conversion still follows OpenAI
Responses semantics. Keeping the namespace stable across calls preserves item
references, encrypted reasoning, tool namespaces, and approval correlation even
when a continuation call has no top-level provider options. For compatibility,
the existing `NewResponses` path with the default `"openai"` identity retains
its per-call OpenAI-first, Azure-fallback option resolution.

Responses streaming uses standard SSE framing, including with a preconfigured
client. If you previously registered a custom `ssestream` decoder in the OpenAI
SDK, change the endpoint to return standard SSE or adapt the body in the client's
HTTP transport. The client still controls the HTTP exchange.

## Configure a call

Set request-scoped headers with `aisdk.WithHeaders`. Headers configured through
`openai.WithRequestOptions` apply to every request; a per-call header overrides
a configured header with the same name. When a credential callback is configured,
it supplies `Authorization` instead of either header value.

Ordinary provider-level results retain final outbound JSON and HTTP response
headers for diagnostics. Core step results omit request bodies by default; see
[how to opt in](../guides/agent-loops.md#inspect-a-steps-model-request).
Raw streaming events are opt-in and precede their normalized content or errors. Calls with recognized code interpreter or Secure MCP
credentials omit raw captures even when requested and restrict diagnostic
headers to safe retry hints. Treat ordinary captures as sensitive; they are not
automatically projected into frontend UI streams or the Gateway's public transport.

Use typed OpenAI options for behavior that is not part of the common model
contract:

```go
store := false
result := aisdk.StreamText(ctx, model,
	aisdk.WithProviderOptions(openai.OpenAIResponsesOptions{
		Store:            &store,
		ReasoningEffort:  "high",
		ReasoningSummary: json.RawMessage(`"auto"`),
	}),
)
```

Leave `ReasoningSummary` nil to use the endpoint default, or set it to
``json.RawMessage(`null`)`` to omit the summary while retaining reasoning effort.
Mantle Luna 6 defaults to omission; explicit values such as `"auto"` take precedence.

Not every option applies to every model. Provider options cover conversation
IDs, response continuation, reasoning, storage, metadata, service tier, tool
controls, text verbosity, and other Responses settings.

## Choose conversation storage behavior

The Responses API can reference stored response items or resend prior content
inline. Set `Store` to `false` for stateless or Zero Data Retention workflows.
The provider preserves encrypted reasoning content where needed for stateless
multi-turn reasoning.

This provider behavior does not replace application chat persistence. Continue
to store the `UIMessage` history needed by your frontend.

## Use built-in tools

Built-in tools are requested through provider tools keyed by their OpenAI ID,
including `openai.web_search`, `openai.code_interpreter`, `openai.file_search`,
`openai.mcp`, `openai.computer`, and `openai.programmatic_tool_calling`.
Hosted-tool calls and results are surfaced as provider-executed parts.
Web-search and file-search results become source parts. URL, file and
container-file annotations attach to the text they support as citations. URL and
file annotations become source parts only when the response contains no
corresponding search results; container-file and file-path annotations always
become source parts.

For `openai.web_search` and `openai.web_search_preview`, omit optional arguments
rather than setting them to `null`. Nulls, wrong types, and invalid enum values
in recognized arguments now fail before the request is sent. An empty `filters`
object and `externalWebAccess: false` on `openai.web_search` are sent as supplied.

`openai.computer` is client-executed. Its tool-call input contains ordered
computer actions and pending safety checks. Return a JSON tool result containing
a `computer_screenshot` by `imageUrl` or `fileId`, plus any acknowledged safety
checks; the provider converts it to a Responses `computer_call_output`.

`openai.programmatic_tool_calling` lets OpenAI execute a hosted JavaScript
program that can invoke function tools. Function-tool `OpenAIToolOptions` can
restrict `AllowedCallers` and declare an `OutputSchema`; the provider preserves
program fingerprints, caller correlation, and program outputs across stateless
and stored continuations.

Provider-executed tools are different from Go tools with an `Execute` function:
they run in OpenAI's environment and follow OpenAI's data and security model.

## Reuse a function from conversation history

When a tool result already introduces a registered function through
`additionalTools`, set `OpenAIToolOptions.OmitFromRequestTools` to `true` on
that function to avoid repeating its definition in the top-level `tools` array.
The Responses adapter still includes the definition in the `additional_tools`
history item. If you omit every function and have no other tools, the request
sends `"tools": []`.

The SDK still validates arguments and can run the function's local `Execute`
handler. To prevent execution, remove the function from the active tool set
or enforce permissions in the handler.

## Recognize refusals

When the model refuses, the refusal arrives as ordinary text and the response
finishes with `content-filter`, unless the same response also calls a function
tool, which finishes with `tool-calls` so the tools still run.

## Handle unsupported generic settings

Responses does not accept every Chat Completions parameter. Unsupported generic
settings are dropped with warnings where the request can proceed. Inspect
`Warnings` in tests and operational telemetry when portable behavior matters.

## Reference

- [`providers/openai`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai)
- [`OpenAIResponsesOptions`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai#OpenAIResponsesOptions)

---

← [Amazon Bedrock](bedrock.md) · [Docs index](../README.md) · [OpenAI-compatible →](openai-compatible.md)
