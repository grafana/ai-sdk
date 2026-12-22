# Streaming over HTTP

Use the HTTP helpers to turn a model stream into a response for AI SDK frontend
hooks. They handle protocol headers, SSE framing, flushing, and stream
termination.

## Choose a response helper

| Client or use case | Helper |
|---|---|
| `useChat` or a UI message stream | `WriteUIMessageStream` |
| Reusable `Agent` behind `useChat` | `WriteAgentUIStream` |
| `useCompletion` or `useObject` | `WriteTextStream` |
| Filter or inspect UI chunks first | `ToUIMessageStream` then `PipeUIMessageStreamToResponse` |
| Consume progressive messages in Go | `StreamUIMessage` |
| Build one final message in Go | `AssembleUIMessage` |

## Serve a chat stream

```go
result := aisdk.StreamText(r.Context(), model,
	aisdk.WithMessages(messages...),
)
if err := aisdk.WriteUIMessageStream(w, result); err != nil {
	log.Printf("streaming response: %v", err)
}
```

Start streaming only after request authentication, validation, and any work that
must still be able to return a normal HTTP status. Once SSE output begins, encode
later failures in the stream; the HTTP status and response format are already
committed.

## Control client-visible content

```go
stream := result.ToUIMessageStream(
	aisdk.WithUIMessageStreamReasoning(false),
	aisdk.WithUIMessageStreamSources(true),
	aisdk.OnUIMessageStreamError(func(err error) string {
		return "The model request failed."
	}),
)
if err := aisdk.PipeUIMessageStreamToResponse(w, stream); err != nil {
	return err
}
```

Do not send internal provider errors directly to users. Without an error
callback, failed tool calls keep the error text the model received; see
[error handling](../best-practices/error-handling.md) for tool error redaction.
Decide explicitly
whether reasoning, sources, metadata, and custom data are safe and useful for
the frontend. Disabling sources does not remove citations attached to text or
provider custom chunks, such as Anthropic's `anthropic.message_start` usage
metadata. Filter those chunks yourself if the frontend must not receive them.

Pass original messages to preserve continuation IDs and collect the final
history:

```go
stream := result.ToUIMessageStream(
	aisdk.WithUIMessageStreamOriginalMessages(messages...),
	aisdk.OnUIMessageStreamFinish(func(state aisdk.UIMessageStreamOnFinishState) {
		persistMessages(state.Messages)
	}),
)
```

To persist during a multi-step run, use `OnUIMessageStreamStepEnd` with
`ToUIMessageStream`, `WriteUIMessageStream`, or `CreateAgentUIStream`. For a
composed stream, set `CreateUIMessageStreamParams.OnStepEnd` to observe the
assembled output, including merged steps. The callback runs before the step
boundary is sent to the client, so slow persistence delays the stream. Check
`AssemblyError` before saving the snapshot. A panic in the step-end callback
reaches the configured error handler without sending an error chunk to the client.

## Write plain text

`WriteTextStream` forwards text deltas without UI-message SSE framing. Use it
with `useCompletion` by selecting the text stream protocol:

```tsx
const completion = useCompletion({
  api: "/api/completion",
  streamProtocol: "text",
});
```

The Go endpoint writes the plain text stream:

```go
result := aisdk.StreamText(r.Context(), model, opts...)
if err := aisdk.WriteTextStream(w, result); err != nil {
	return err
}
```

`useObject` consumes streamed JSON through the same helper; see
[Structured output](structured-output.md#stream-json-to-useobject).

## Compose a stream

Use `CreateUIMessageStream` when an endpoint needs to merge model output with
application-generated chunks such as progress or typed data. The supplied
`UIMessageStreamWriter` can write chunks or merge another UI stream. Keep one
owner responsible for closing and error mapping.

That owner also frames the stream. `CreateUIMessageStream` adds no chunks of its
own, so write `StartChunk` and `FinishChunk`, or merge a
`StreamTextResult.ToUIMessageStream` that already carries them. A start chunk
written without a message ID receives the response message ID, which continues
the last `OriginalMessages` entry when that entry came from the assistant:

```go
stream := aisdk.CreateUIMessageStream(aisdk.CreateUIMessageStreamParams{
	OriginalMessages: history,
	Execute: func(writer *aisdk.UIMessageStreamWriter) error {
		result := aisdk.StreamText(r.Context(), model, aisdk.WithMessages(history...))
		return writer.Merge(result.ToUIMessageStream(
			aisdk.WithUIMessageStreamOriginalMessages(history...),
		))
	},
})
err := aisdk.PipeUIMessageStreamToResponse(w, stream)
```

The merged model stream writes the start and finish chunks here. An endpoint that
writes only its own chunks calls `aisdk.StartChunk("")` and `aisdk.FinishChunk`
itself.

## Distinguish consumer cancellation

Use [`CreateUIMessageStreamWithContext`](https://pkg.go.dev/github.com/grafana/ai-sdk#CreateUIMessageStreamWithContext)
when a composed stream's consumer can stop reading. For HTTP, pass
`r.Context()`. For a channel consumer, create a cancellable context and cancel it
when abandoning the stream. `OnFinish` receives the partial message with
`IsCancelled` set, unless a producer abort, failure, or assembly error was already
observed. `IsAborted` retains its producer-abort meaning. Cancellation after the
callback has run does not call it again. A `finish` or `error` chunk alone does not declare a producer outcome: while
`Execute` is running, cancellation can still set `IsCancelled`. A producer failure
means an error returned by `Execute`, including a recovered panic.

Use `writer.Context()` for producer calls. `Merge` returns promptly on consumer
cancellation, but its source channel has its own owner. In particular, the existing
`ToUIMessageStream` adapter still needs a reader until it closes. Keep that cleanup
in the producer that created it:

```go
stream := aisdk.CreateUIMessageStreamWithContext(r.Context(), aisdk.CreateUIMessageStreamParams{
    Execute: func(writer *aisdk.UIMessageStreamWriter) error {
        result := aisdk.StreamText(writer.Context(), model, aisdk.WithMessages(history...))
        source := result.ToUIMessageStream()
        err := writer.Merge(source)
        if err != nil {
            for range source {
            }
        }
        return err
    },
    OnFinish: func(state aisdk.UIMessageStreamOnFinishState) {
        persistPartialMessage(state.ResponseMessage, state.IsCancelled)
    },
})
err := aisdk.PipeUIMessageStreamToResponse(w, stream)
```

The finish callback can run before producer cleanup completes. A producer that
ignores cancellation can keep running; the SDK cannot stop arbitrary goroutines
or close a channel owned by the caller. An HTTP write failure alone is not a
consumer cancellation signal: the HTTP helper still drains the stream. Bind the
new constructor to the request context to observe the disconnect separately from
a producer abort. Existing `CreateUIMessageStream` calls keep their behavior.

## Consume streams safely

A `StreamTextResult` has one underlying stream consumer. Do not call
`FullStream`, `ToUIMessageStream`, and an HTTP writer on the same result.
Whichever path you choose must drain the stream or cancel its context.

Use `r.Context()` so client disconnects stop provider calls and tools. Use model
output timeouts to detect gaps between content chunks. If the provider sends a
finish or error but leaves the stream open, use an operation or step timeout
or a caller deadline to bound that wait. Verify streaming in the deployed path,
including reverse proxies that may buffer SSE.

## Resume an assembled message

Pass [`WithUIMessageReaderInitialMessage`](https://pkg.go.dev/github.com/grafana/ai-sdk#WithUIMessageReaderInitialMessage)
to either reader to resume an isolated copy of persisted assistant state.
Tool/approval continuations update matching parts without duplicates; new deltas
still require start chunks. Non-assistant seeds contribute only their ID.
Reader error contracts are unchanged; lifecycle/error API work remains in
[#181](https://github.com/grafana/ai-sdk/issues/181).

## Reference

- [`WriteUIMessageStream`](https://pkg.go.dev/github.com/grafana/ai-sdk#WriteUIMessageStream)
- [`CreateUIMessageStream`](https://pkg.go.dev/github.com/grafana/ai-sdk#CreateUIMessageStream)
- [UI message stream protocol](../concepts/wire-protocol.md)

---

← [Agent loops](agent-loops.md) · [Docs index](../README.md) · [Retry and timeout →](retry-and-timeout.md)
