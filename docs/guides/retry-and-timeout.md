# Retry and timeout

Model calls depend on remote services and should always have bounded latency.
Use retries for brief transient failures and timeouts to stop work that no
longer serves the caller.

## Configure retries

The orchestration layer defaults to two retries, for at most three attempts.
Only `provider.APICallError` values marked retryable are retried. Provider
responses such as `Retry-After` are honored when reasonable.

```go
result := aisdk.StreamText(ctx, model,
	aisdk.WithMaxRetries(2),
	// other options
)
```

The same budget covers a retryable provider error that arrives inside the
response stream before the attempt produced any output, such as an overload
event sent right after the response starts. The SDK drops the failed attempt and
calls the same model again. `OnError` is not called for a recovered attempt.
With raw chunks enabled, those of a dropped attempt have already been forwarded.

Once an attempt produces output (text, reasoning, tool input, a tool call, a
source, a file or custom content) its errors are not retried. Each step makes at
most `maxRetries + 1` model calls across both kinds of failure. A negative
value fails the call before the model is invoked.

Set `WithMaxRetries(0)` when another layer owns retry policy or when duplicate
requests are unacceptable. Retrying a model call can increase latency and cost;
it does not guarantee the same output.

## Bound the operation

```go
result := aisdk.StreamText(ctx, model,
	aisdk.WithTimeout(aisdk.TimeoutConfig{
		Total:      45 * time.Second,
		Step:       20 * time.Second,
		FirstChunk: 15 * time.Second,
		Chunk:      10 * time.Second,
	}),
)
```

- `Total` limits the complete operation, including tool steps and retry delays.
- `Step` limits one step, including model calls, retries, and local tool execution.
- `FirstChunk` limits how long each streaming step can wait for its first
  non-empty text, reasoning, tool-input delta, file, reasoning file, or tool
  call.
- `Chunk` limits the gap between those semantic output parts after output
  begins.

`FirstChunk` and `Chunk` apply only to `StreamText`. Non-content events such as
metadata, starts, ends, raw events, and empty deltas do not reset them. When the
effective tool choice is `none`, the SDK withholds tool input and tool calls
before checking these timeouts. Withheld events neither satisfy `FirstChunk`
nor reset `Chunk`. Finish, error, or stream closure clears these timers. If the
provider sends more semantic output after a finish or error, `Chunk` can start
again. Neither timer limits local tool execution after the provider stream closes.

Timeouts are disabled unless configured. Choose values from the calling
endpoint's latency budget; the example values are illustrative.

Always pass the caller's context. Its cancellation or deadline composes with
SDK timeouts and interrupts retry waits.

When `StreamText` handles cancellation during provider startup or streaming, or
when `PrepareStep` returns an error after the operation context is canceled, it
calls `OnAbort` and emits `StreamAbort` (UI `abort`). The abort does not call
`OnError` or `OnFinish`. `Err()` reports an unresolved invocation failure,
not every observed stream error, and can be nil after an abort. Watch for
`OnAbort` or the abort event rather than relying on `Err()` alone.

`StreamAbort.Reason` describes the context cause, not which timer fired. In
particular, `Step`, `FirstChunk`, and `Chunk` can all produce `context canceled`.
`GenerateText` and `Agent.Generate` return the error from canceled startup or
the context cause if cancellation occurs while streaming. An observed error
from that stream does not mask the abort.

## Distinguish stream events from failed calls

A provider error can be followed by more output and a valid finish. The error
is still observable in `FullStream` and `OnError`. If the step recovers and the
invocation succeeds, `Err()` is nil and `GenerateText` and `Agent.Generate`
return the result. A native failed finish is not recovery, even when its
projected reason is `length`; a fatal stream processing error is never cleared
by a later finish. Failed steps cannot start new tool execution or another
model call.

When migrating code that used `Err()` or a collecting call to detect every
provider error event, use `StreamText` and inspect the error events or
`OnError` instead. This does not replay the stream and does not change browser
error handling. The default UI stream continues to mask provider diagnostics.

## Bound local tool execution

Set a default tool deadline and override it by exact tool name when tools have
different latency budgets. For example, allow lookups two seconds but give
report generation eight:

```go
aisdk.WithTimeout(aisdk.TimeoutConfig{
	Tool: 2 * time.Second,
	Tools: map[string]time.Duration{
		"build_report": 8 * time.Second,
	},
})
```

Each local call gets its own deadline after it leaves the execution queue, even
when resuming an approved call. A tool that returns a deadline error produces a
normal tool error. Other tools and the model loop can continue. The caller's
context and total or active step budget can still cancel the operation first.
Calls resumed from approved history run before the first step, so no step
budget applies yet.

`TimeoutConfig` contains a map and is no longer comparable with `==` or usable
as a map key. Use keyed struct literals and compare fields when needed.

Tool cancellation is cooperative. Pass the supplied context to blocking calls
and return its error when canceled. A tool that ignores the context can keep
running and hold its slot until it returns; cancellation cannot undo side effects.

## Avoid stacked retries

Provider clients may retry independently. The Anthropic Go client retries by
default, so enabling both layers can multiply attempts. Choose one owner:

- keep SDK retries when you want common behavior across providers; or
- disable SDK retries when provider-specific policy is intentional.

Also account for `fallback`: each candidate can have its own retry attempts.
A five-step agent with retries and fallback can make many more provider calls
than one user request suggests.

## Retry only safe work

The SDK retries provider calls, not completed tool side effects. Tool execution
must still be idempotent or protected with operation IDs when a surrounding
application may repeat the overall request.

Observe attempt counts, final error categories, latency, and usage so retry
policy can be tuned from real traffic.

## Reference

- [`WithMaxRetries`](https://pkg.go.dev/github.com/grafana/ai-sdk#WithMaxRetries)
- [`TimeoutConfig`](https://pkg.go.dev/github.com/grafana/ai-sdk#TimeoutConfig)
- [`provider.APICallError`](https://pkg.go.dev/github.com/grafana/ai-sdk/provider#APICallError)

---

← [Streaming over HTTP](streaming-http.md) · [Docs index](../README.md) · [Fallback and registry →](fallback-and-registry.md)
