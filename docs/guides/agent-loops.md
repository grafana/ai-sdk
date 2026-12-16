# Agent loops

An agent loop lets a model call tools, receive their results, and continue until
it can answer or a stop condition ends the run.

Use direct `StreamText` or `GenerateText` when one call owns its configuration.
Use `ToolLoopAgent` when multiple handlers, jobs, or tools should share the same
model, instructions, tools, and callbacks.

## Add multiple steps to a call

Direct generation defaults to one model step. Opt into a bounded loop:

```go
result := aisdk.StreamText(ctx, model,
	aisdk.WithSystem("Use tools when needed; do not invent tool results."),
	aisdk.WithModelMessages(provider.UserText(prompt)),
	aisdk.WithTools(tools),
	aisdk.WithStopWhen(aisdk.StepCountIs(5)),
)
```

A step limit is a safety boundary, not a quality target. Choose the smallest
limit that supports the workflow. `HasToolCall("finalAnswer", "handoff")` stops
once the latest step calls any of the named tools, or you can supply another
`StopCondition`.

Use `WithPrepareStep` when later steps need different active tools, messages,
model settings, or runtime context. Keep ordinary loops simple; step preparation
is most useful for staged workflows and policy enforcement.

### Migrate step-indexed telemetry

Model step numbers now start at `0`, matching Vercel's SDK and Go's existing
`PrepareStep` numbering. If you filter for the first model step, change `== 1`
to `== 0`. Add `1` only for human-readable step labels. When comparing persisted
telemetry across versions, subtract `1` from old model step numbers; leave
`StepCountIs(n)` unchanged.

An approved tool from input history can execute before the first model call.
Go's `OnToolCallStart` and `OnToolCallFinish` report `-1` (formerly `0`) and an
empty model for that execution. Use a separate resume bucket: `-1` is not a
valid index into the recorded steps. Vercel's tool execution callbacks do not
carry a step number. These changes do not affect the UI stream or provider
requests.

## Inspect a step's model request

Step results and full-stream step starts omit request bodies and messages by
default. If you previously read `step.Request.Body`, add
[`WithInclude`](https://pkg.go.dev/github.com/grafana/ai-sdk#WithInclude) with
`Include{RequestBody: true}` to the call. Opt into `RequestMessages` instead
when you need the effective model messages after `PrepareStep`, including
any system instructions in those messages. Use the same option in reusable
Agent settings or per call via `WithAgentOptions`.

Both core request fields now use `aisdk.RequestMetadata` rather than provider
metadata. Check `StreamStartStep.Request` for nil before reading it: a step
start without retained request data has no request metadata. Treat retained
request data as read-only; the event and step result share it.

Only enable retention for diagnostics that need it: the request can contain
sensitive content and large inline files. Provider middleware capture is
unchanged. The SDK does not automatically include request data in UI chunks;
if you use `WithUIMessageStreamMessageMetadata`, avoid forwarding request data
from step-start events. `GenerateText` and `Agent.Generate` still use the
streaming provider call, so no unary response body is available to retain.

## Create a reusable agent

```go
agent := aisdk.NewToolLoopAgent(model,
	aisdk.WithToolLoopAgentID("incident-assistant"),
	aisdk.WithToolLoopAgentOptions(
		aisdk.WithInstructions("Help operators investigate incidents."),
		aisdk.WithTools(tools),
		aisdk.WithStopWhen(aisdk.StepCountIs(8)),
	),
)

result, err := agent.Generate(ctx,
	aisdk.WithAgentPrompt("Investigate the payment API alert."),
)
```

Reusable settings apply to every call. Per-call options can add messages,
headers, callbacks, and runtime context. An Agent defaults to a 20-step limit
when no stop condition is configured; set an explicit lower bound for your
application.

Runtime context reaches tools through `ToolExecutionOptions.Context`. Use it for
request-scoped application state such as tenant services or authorization
objects, not as a replacement for `context.Context` cancellation.

## Stream an agent to `useChat`

```go
if err := aisdk.WriteAgentUIStream(
	w,
	r.Context(),
	agent,
	body.Messages,
); err != nil {
	log.Printf("streaming agent response: %v", err)
}
```

The helper validates and converts UI message history, runs the Agent, and writes
the UI message SSE stream. The [full-stack chat guide](../getting-started/full-stack-chat.md)
shows the corresponding direct `StreamText` endpoint.

## Load persisted tool history safely

The UI helper validates nonempty history on a clone before invoking the Agent.
It checks tool states and configured static schemas, normalizes obsolete or
incompatible terminal history at the supported gates, and uses that clone for
conversion and response assembly. Caller history is unchanged.

Dynamic tools skip static schemas; application metadata/data and unrepresented
provider-tool schemas are not validated. History validation does not call
`Tool.ValidateInput`, and direct conversion/`StreamText` do not acquire these gates.
See [`CreateAgentUIStream`](https://pkg.go.dev/github.com/grafana/ai-sdk#CreateAgentUIStream)
and the [validation contract](../../openspec/specs/agent-tool-loop/spec.md#requirement-static-tool-schemas-use-pinned-agent-normalization-gates)
for terminal-state rules.

## Limit concurrent tool execution

Set [`WithToolCallConcurrency`](https://pkg.go.dev/github.com/grafana/ai-sdk#WithToolCallConcurrency)
to cap local tool work within each model step or when resuming approved calls.
Use a limit of one for tools that must execute sequentially in model-call order,
even if approval responses arrived out of order. Without a limit, local tool
calls run concurrently and their outputs stream as the tools finish.

Set the limit on a direct generation or on reusable agent settings. An agent
call can override its configured limit. The cap applies per generation, not
globally across requests or to provider-executed tools.

## Continue after a step that ran no tools

Local tools run only when a model call finishes with `stop` or `tool-calls`. A
call that hits the output limit, for example, can still contain a complete tool
call. That call keeps no result, and sending the conversation again fails with
[`MissingToolResultsError`](https://pkg.go.dev/github.com/grafana/ai-sdk#MissingToolResultsError).

Before your loop continues, pass the conversation to
[`CloseUnresolvedToolCalls`](https://pkg.go.dev/github.com/grafana/ai-sdk#CloseUnresolvedToolCalls)
with text that tells the model why the call did not run. The helper gives each
such call an error result, so the model can call the tool again. Calls that wait
for approval and provider-executed calls stay unchanged.

```go
messages = append(messages, result.ResponseMessages()...)
messages = aisdk.CloseUnresolvedToolCalls(messages,
    "This call did not run because the reply hit the output limit. Call it again if you still need it.")
```

## Design bounded agents

- Give every loop an explicit stop condition.
- Keep tools narrow, validated, and cancellable.
- Require approval for consequential actions.
- Treat tool errors as expected workflow outcomes when recovery is possible.
- Observe step count, provider calls, latency, and token usage.
- Scope agent credentials to each tool's approved operations.

A loop can produce several provider calls, and retries or fallback can multiply
that number. Set total and per-step timeouts accordingly.

## Reference

- [`ToolLoopAgent`](https://pkg.go.dev/github.com/grafana/ai-sdk#ToolLoopAgent)
- [`StopCondition`](https://pkg.go.dev/github.com/grafana/ai-sdk#StopCondition)
- [`WithPrepareStep`](https://pkg.go.dev/github.com/grafana/ai-sdk#WithPrepareStep)

---

← [Structured output](structured-output.md) · [Docs index](../README.md) · [Streaming over HTTP →](streaming-http.md)
