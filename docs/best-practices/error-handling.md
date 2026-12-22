# Error handling

Errors appear differently before a response starts, during an asynchronous
stream, and after a blocking generation. Handle each boundary deliberately.

## Blocking calls return errors

`GenerateText` and `output.GenerateObject` return generation failures directly:

```go
result, err := aisdk.GenerateText(ctx, model, opts...)
if err != nil {
	return fmt.Errorf("generating summary: %w", err)
}
```

Schema construction and provider constructors that perform setup can also return
errors before any model call begins.

## Streaming calls report errors through the result

`StreamText` returns immediately. Observe errors while consuming the stream and
check the final result:

```go
result := aisdk.StreamText(ctx, model,
	aisdk.OnError(func(err error) {
		log.Printf("model stream: %v", err)
	}),
)

for part := range result.FullStream() {
	if streamErr, ok := part.(aisdk.StreamError); ok {
		log.Printf("stream event: %v", streamErr.Error)
	}
}

if err := result.Err(); err != nil {
	return err
}
```

The callback is useful for telemetry; it does not consume or recover the error.
Avoid logging the same failure at every layer unless each record has a distinct
purpose.

## Map HTTP errors before and after streaming starts

Before headers are committed, validate requests and return ordinary HTTP status
codes. After an SSE response starts, an HTTP status can no longer be replaced;
the failure must be represented in the stream.

Use `OnUIMessageStreamError` to return a safe client-facing message while
retaining the original error in server telemetry:

```go
stream := result.ToUIMessageStream(
	aisdk.OnUIMessageStreamError(func(error) string {
		return "The model request could not be completed."
	}),
)
```

Setting the callback also redacts failed tool calls in `tool-output-error` and
`tool-input-error` chunks. Without it, those chunks carry the error text the
model received as the tool result, while stream errors are still masked. Keeping
the model's text lets UI messages sent back with the next request reproduce the
history the model saw; models that bind reasoning to earlier messages, such as
Anthropic models with preserved thinking, reject a changed tool result. To keep
details from both the model and the client, return a safe error from the tool.
Use `WithUIMessageStreamRedactToolErrors(false)` to limit the callback to stream
errors, or `true` to redact tool errors without one.

Register [OnUIMessageStreamWarning](https://pkg.go.dev/github.com/grafana/ai-sdk#OnUIMessageStreamWarning)
to observe a warning when a changed tool error is followed by reasoning from a
later step. It fires once per UI stream, names the first mismatched tool call,
and includes neither the original nor the redacted error text. No warning is
reported when reasoning is hidden, stays in the same step, or the texts match.
The callback runs synchronously before the reasoning chunk is forwarded; it
does not change the chunks or repair the history. Go does not log this warning
globally, so configure the callback when monitoring redacted streams.

Never expose provider response bodies, credentials, internal URLs, or policy
details to an untrusted client. The same callback on `CreateUIMessageStream`
also receives panics recovered from `Execute`, whose text can carry internal
values, so map them to a fixed message and log the detail server-side.

## Classify provider failures

Providers use `provider.APICallError` for HTTP and transport failures. It carries
status, retryability, response metadata, and the original cause where available.
Use `errors.As` to inspect typed provider failures:

```go
var apiErr *provider.APICallError
if errors.As(err, &apiErr) {
	recordProviderFailure(apiErr.StatusCode, apiErr.IsRetryable)
}
```

For an established stream, a non-nil `apiErr.Stream` carries stream-specific
origin and normalized provider details, when available. Its inferred status
may differ from `apiErr.StatusCode`: no HTTP response status changed when the
provider sent an in-band error. Treat its raw data as sensitive and do not
serialize it into a public error response.

The SDK may wrap repeated setup failures in `RetryError`, so preserve error
chains with `%w`. Stream retryability does not permit replay of an established
stream. For error events followed by recovery, see
[retry and timeout](../guides/retry-and-timeout.md#distinguish-stream-events-from-failed-calls).

## Treat cancellation separately

```go
if errors.Is(err, context.Canceled) {
	return nil
}
if errors.Is(err, context.DeadlineExceeded) {
	recordTimeout()
	return err
}
```

Client disconnects are expected for streaming endpoints. A deadline is also an
expected control path, though frequent timeouts may indicate a service problem.
Distinguish caller cancellation, total timeout, step timeout, and idle stream
timeout in observability.

## Handle partial work

A failed multi-step run may already have emitted text or completed tools. Do not
assume an error means nothing happened. Side-effecting tools need idempotency and
a durable operation record when retries can occur outside the SDK.

---

← [Production checklist](production.md) · [Docs index](../README.md) · [Security →](security.md)
