# OpenAI-compatible APIs

Use this provider for servers implementing the OpenAI Chat Completions shape at
`/v1/chat/completions`, including vLLM, LM Studio, Kimi/Moonshot, and similar
hosted or local endpoints.

The [OpenAI provider](openai.md) supports OpenAI's Responses API.

## Install

```bash
go get github.com/grafana/ai-sdk/providers/openai-compatible
```

## Connect to a server

```go
model := openaicompatible.New(
	"moonshotai/Kimi-K2-Instruct",
	openaicompatible.WithProviderName("vllm"),
	openaicompatible.WithBaseURL("http://localhost:8000/v1"),
)
```

Add `WithAPIKey` when the endpoint requires bearer authentication. It is
optional so local servers do not need dummy credentials. When your application
rotates a key, configure
[`WithAPIKeyFunc`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai-compatible#WithAPIKeyFunc)
instead. The callback receives the request context on every attempt, including
retries. If the callback fails or returns an empty key, the model does not send
the request. When a callback is configured, it supplies Authorization even if
a static or call header also sets it.

The base URL normally includes `/v1`; the provider adds the Chat Completions
path. Set a stable provider name so logs and metrics identify the actual
service. Continue with [Generate text from Go](../getting-started/backend-only.md)
or [Full-stack chat](../getting-started/full-stack-chat.md).

## Enable optional compatibility features

Compatible servers vary beyond the common request shape. Enable features only
after verifying the target server:

```go
model := openaicompatible.New(
	modelID,
	openaicompatible.WithBaseURL(baseURL),
	openaicompatible.WithAPIKey(apiKey),
	openaicompatible.WithIncludeUsage(true),
	openaicompatible.WithStructuredOutputs(true),
)
```

Some servers reject streaming `stream_options`; usage metadata is therefore
opt-in. JSON-schema response formats are also opt-in because not every server
implements them correctly.

## Reuse uploaded files

When your server accepts uploaded file IDs, pass a user file part with
[`ReferenceDataContent`](https://pkg.go.dev/github.com/grafana/ai-sdk/provider#ReferenceDataContent):

```go
file := provider.FilePart("application/pdf", provider.ReferenceDataContent(
	json.RawMessage(`{"custom-provider":"file-123"}`),
))
```

For a model configured with `WithProviderName("custom-provider.chat")`, the
adapter selects the exact `custom-provider` entry and sends `file.file_id`.
It uses the trimmed segment before the first dot; it does not camel-case or
otherwise normalize reference keys. The default namespace is `openai-compatible`.
A missing entry fails before the request is sent, while an explicitly empty
ID remains empty for the server to validate. Media type and filename do not
change the reference representation.

The adapter does not upload files. Synthetic request tests cover conversion, but
each target server must support the emitted file-ID format.

## Send multipart tool results

Enable [`WithMultipartToolContent`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai-compatible#WithMultipartToolContent)
when the server accepts native content arrays on tool messages. Without the
opt-in, the adapter sends those arrays as JSON strings. Scalar results, errors
and denials are unaffected.

Multipart results preserve part order and can include text, images, video,
inline WAV or MP3 audio, inline PDFs and uploaded file references. References
use the same provider namespace as user files. The adapter forwards supported
URL strings as supplied. Audio and PDF URLs, including
data URLs supplied as URLs, and custom parts fail before the request. Verify the
part types you use against your server; offline request snapshots do not prove
live acceptance.

## Adapt small request differences

Use static headers and query parameters for service configuration. Keep
`WithRequestTransform` focused on small, well-tested JSON shape differences. A
server with substantially different messages, streaming events, or tool
semantics needs a dedicated provider.

When a rewrite needs to explain a compatibility adjustment, use
[`WithRequestTransformAndWarnings`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai-compatible#WithRequestTransformAndWarnings).
Append to the warnings received by the callback to retain conversion warnings.
These warnings reach direct provider results and core generation or streaming
results. Both transform options replace the same callback: the last option wins,
and a nil callback disables it. A model can invoke the callback concurrently, so
synchronize any mutable state captured by the callback.

Per-call `OpenAIOptions` cover compatible reasoning and schema settings where
the server supports them. Unsupported values may be ignored or rejected by the
server, so include the target implementation in integration tests.

Forwarded `openaiCompatible` prompt options are opaque JSON values. The adapter
does not normalize nested keys or round numbers to `float64`. A user message
with a single text part uses that part's options, not the enclosing message's.
Forwarded extensions override same-name fields at their location, except that a
generated Google thought signature replaces the extension's tool-call
`extra_content`.

## Read array-valued response content

Some compatible servers return an array instead of a string in assistant
`message.content` or streaming `delta.content`. The adapter emits supported
blocks in order: `text` becomes text, and the text fragments inside a
`thinking` block are joined into reasoning. Unsupported block types are
ignored. This applies to responses only; it does not change request formatting.

## Read tool-call arguments

Direct `DoGenerate` results and completed `DoStream` tool-call parts preserve
Chat argument strings, including empty strings, whitespace, and malformed
JSON. If you use `StreamText` or `GenerateText` to execute tools, the SDK core
uses `{}` for blank arguments and rejects malformed nonblank arguments before
execution.

## Terminate streamed events with a blank line

Compatible servers must end each SSE event with a blank line. A final
`data:` frame without that delimiter is discarded, including any finish reason
or usage it carries. If the stream otherwise ends cleanly without a finish
reason or a prior terminal error, it reports a missing-finish error.

The provider limits each SSE event to 64 × 1024 × 1024 UTF-16 code units.
This counts the joined data, including newlines between `data:` lines. An
oversized event or pending line ends the stream with a non-retryable error
that reports `sse: event exceeds size limit`. There is no limit on the total size of a stream. If necessary, split a large
payload across complete events supported by the provider protocol.

## Recognize refusals

A refusal the server returns instead of content arrives as text, and a `stop`
finish becomes `content-filter` with `stop` as the raw reason. Non-string
refusal values are ignored.

## Preserve Chat-specific output

Construct the model with `WithChatCompletionMetadata()` when a protocol codec
needs refusal or log probabilities. The setting belongs to the model, so clients
cannot enable it through provider options and no client namespace is rewritten.
Request probabilities through the configured provider namespace using native
`logprobs` and `top_logprobs` passthrough fields.

The resolved provider metadata namespace contains `chatCompletion`; use
`ChatCompletionMetadataKey` and decode its value as `ChatCompletionMetadata`.
Unary responses carry complete values. Streaming concatenates refusal fragments
and appends both logprob channels, publishing them only on the finish part.
There are no custom content parts, so the metadata does not accumulate in message
history or UI content; the refusal text itself arrives as ordinary text. Native token accounting, including cache-write and audio
counts and absent-versus-zero distinctions, remains in `Usage.Raw`.

Only the first choice's metadata is decoded. Invalid extensions are dropped with
a unary warning or a non-retryable recoverable stream error; ordinary content and
later chunks remain available. Empty logprob objects are absent. The opt-in Go
extension has synthetic HTTP and frontend coverage, not live provider recordings;
default behavior remains unchanged. Multiple choices and audio output are not added.

## Reference

- [`providers/openai-compatible`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai-compatible)
- [`OpenAIOptions`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/openai-compatible#OpenAIOptions)

---

← [OpenAI](openai.md) · [Docs index](../README.md) · [Writing a provider →](writing-a-provider.md)
