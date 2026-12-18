# Fallback and registry

Use fallback when a model call should try an ordered backup after an eligible
failure. Use a registry when configuration or a server request selects a model
with an ID such as `bedrock:model-id`.

These capabilities solve independent problems:

- [Fallback](#build-an-ordered-fallback) keeps calls available when a preferred
  model fails.
- [Provider registries](#resolve-provider-oriented-model-ids) construct a model
  selected by a provider-oriented ID.
- [Custom providers](#expose-a-restricted-model-namespace) expose a small
  application-controlled set of model names.

A dynamically selected model can itself be a fallback when the application
needs both runtime selection and failover.

## Build an ordered fallback

Pass candidates to `fallback.New` in priority order:

```go
model, err := fallback.New(
	primary,
	secondary,
	emergency,
)
if err != nil {
	return err
}

result, err := aisdk.GenerateText(ctx, model, opts...)
```

Every model call starts with `primary`. The fallback forwards the same messages,
tools, provider options, and output requirements to each candidate until one
succeeds.

`fallback.New` accepts any positive number of initialized candidates. One
candidate is valid and provides no failover. An empty list returns
`fallback.ErrNoCandidates`.

All candidates should support the call's required input types, tools, structured
output, and context size. Candidate changes can affect quality, latency, cost,
and provider-specific metadata.

## Understand candidate selection

The default policy moves to the next candidate for:

- retryable `provider.APICallError` values;
- errors that are not `provider.APICallError` values.

The chain stops for:

- non-retryable API errors;
- status-400 API errors with a recognized context-window signal;
- cancellation or expiry of the request context.

The HTTP 400 context-window veto also applies if the provider marks the error
retryable. It looks for phrases in the message or raw error data. It can match
unrelated text, and it does not compare the candidates' context limits. Keep
it as a conservative default; a later model might in fact have room.

A candidate-returned `context.DeadlineExceeded` can advance to the next candidate
when the request context remains active because the default policy treats it as
a non-API error.

At the fallback model boundary, an exhausted chain preserves all candidate
errors, with the last failure first. `StreamText` and `GenerateText` can retry the complete chain and return a
`RetryError` after retry exhaustion.

A custom decider can apply application-specific eligibility rules:

```go
model.WithDecider(func(err error) bool {
	return shouldTryNextCandidate(err)
})
```

Each call and each tool-loop step begins at the first candidate. A secondary
that serves one step does not become the first candidate for later steps.

## Know the streaming commitment point

A streaming call can move to the next candidate when `DoStream` returns an error,
returns an invalid result, or closes before yielding any part. A premature close
returns `ErrPrematureStreamEnd` to the decider. The fallback commits after its
first provider part, including an error or a bookkeeping event such as
`stream-start`. Commitment can therefore happen before client-visible content.

This changes the previous leading-error behavior: an initial `PartError` now
selects that candidate and is replayed exactly once with subsequent parts in
their original order. Its retryable flag does not select another candidate.

Errors that arrive after commitment are returned through that stream. The
fallback does not start another candidate for that call.

This boundary prevents one response from combining output produced by different
models. It does not establish that a provider did no work before the first part.

OpenAI Responses peeks for startup failures before handing back a stream.
After `response.in_progress`, it waits up to 50 ms for each additional startup
event. A bundled error can be returned from setup and evaluated by fallback;
the same error after handoff stays in the selected stream, even if no token
has appeared. The short grace preserves early error reporting without waiting
for the first token. It is not proof that a provider stopped, did not bill, or
ran no provider-side tools. In a classified SSE error with a nonempty message,
exact `insufficient_quota` is non-retryable (code, or error type on a regular
error frame); an ordinary rate limit can still advance during setup.

Each stream candidate receives a cancelable child context. Cancel the request
when abandoning a stream: the bridge stops even if the consumer is blocked.
Abandoned streams receive cleanup bounded by both duration and part count.
Fallback never closes provider-owned channels. A provider that ignores context
cancellation may still retain its own producer or a synchronous setup call;
fallback cannot force provider code to stop.

## Buffer a complete response before selection

For short decisions that do not need incremental output, opt in to buffering:

```go
model, err = model.WithBufferedStream(1<<20, 30*time.Second)
if err != nil {
    return err
}
```

The limits apply to each candidate: up to 1 MiB of JSON-encoded parts in this
example, a fixed ceiling of 4096 parts, and 30 seconds for setup and streaming.
The parent request deadline and cancellation still take precedence. This option
affects `DoStream`, including Go `GenerateText`; it does not change `DoGenerate`.

Selection waits for the stream to close after a successful finish part. Leading
or later error events, missing or interrupted finish and attempt timeouts reach
the configured fallback decider. Failed partial output and usage are discarded. A successful
candidate's parts, response metadata and usage are replayed unchanged. Buffer
limit errors stop the default chain; a custom decider can choose otherwise.

Candidates can use different models and providers, such as Luna on Mantle,
Luna on OpenAI, then Haiku on an approved Claude provider. Ensure every candidate
supports the prompt, context size and required output. Provider-specific options
are forwarded unchanged: the caller must choose options valid for the chain.

Buffering delays all output and does not undo provider-executed tools or other
remote side effects. Use it only for safely repeatable calls. Bound SDK/client
retries as well as fallback attempts, and meter the actual serving model rather
than the wrapper's primary identity. Failed work can still incur provider costs.

This is a Go extension. The registered Vercel core has no equivalent fallback
wrapper, and its `generateText` uses `doGenerate` rather than collecting a stream.

## Observe candidate decisions

The [model observer](https://pkg.go.dev/github.com/grafana/ai-sdk/fallback#Model.WithAttemptObserver)
reports one decision per invoked candidate. Outcomes are
`selected`, `failed`, and `canceled`; `WillFallback` is true only when a failed
attempt is eligible to advance, another candidate exists, and the request is
live at decision time. Later cancellation, including during the observer, may
prevent that next invocation. Subsequent attempt records establish which
candidates were actually invoked. The one-based index distinguishes candidates
with identical provider/model identities.

Cancellation observable immediately after the decider returns takes precedence
over its answer: the event is `canceled`, its error preserves the context cause,
and `WillFallback` is false. After a failed decision to advance, later cancellation
does not rewrite the event already delivered, but stops the next invocation and
remains in the returned error chain. `SourceErr` separately preserves the owned
candidate error before this cancellation substitution; it does not change the
error returned to the caller.

Use a [request-scoped observer](https://pkg.go.dev/github.com/grafana/ai-sdk/fallback#WithAttemptObserver)
to collect decisions for one call without changing a shared model. It runs before
and independently of the model observer. A child registration replaces inherited
request observation; a nil callback disables it without affecting the model
observer. Use separate contexts for independently captured calls and synchronize
an accumulator if calls sharing that context can run concurrently.

Request observation includes repeated SDK steps, retries and nested fallback
calls using that context. Candidate indices restart per fallback invocation;
this hook does not automatically group a trace or add provider metadata.
Native source errors are in-process diagnostics and may contain credential
echoes. Choose the fields your application publishes rather than serializing
whole error trees. Observation and logger field policies do not rewrite values
returned to the caller.

For ordinary streaming, the finish timestamp is the selection decision time, not the
end of the selected stream. With buffering, it is the complete stream decision time. Post-selection error events remain stream data.
Observers run synchronously and must return promptly; enqueue into a bounded
queue when exporting records. Observer panics are isolated from model calls.

## Combine retries and fallback deliberately

Provider clients, SDK orchestration, and fallback can each create additional
attempts:

1. A provider client may retry one candidate internally.
2. Fallback may advance through the candidate list.
3. If the full chain returns a retryable error, SDK retry policy may start the
   chain again from the first candidate.

Set retry and fallback limits from the request's latency and cost budget. Make
side-effecting tools idempotent and monitor provider attempts per application
request. Provider retries × candidate count × SDK attempts can multiply physical
calls. A failed attempt may still be billable, so fallback does not guarantee that
a request incurs model costs only once. See [Retry and timeout](retry-and-timeout.md).

To configure fallback behind a public Grafana AI Gateway model, see
[Configure Gateway fallback](../providers/grafana-gateway.md#configure-fallback).

## Account for usage

Each `StepResult.Usage` reports usage from the candidate that served that step.
The top-level `Usage` and `TotalUsage` both sum input-token and output-token
totals across completed steps. Cache, text, reasoning, and raw usage breakdowns
remain available on each step and are not aggregated.

Failed candidate usage is not added to any of these values. A provider may bill
work performed before an error even when it returns no usage data, so the
reported total can be lower than provider billing for the complete request.

Attach logging, metrics, or observability middleware to each candidate before
calling `fallback.New` to record candidate-level attempts. Error responses may
still omit token usage.

## Identify the serving provider

Successful provider response metadata passes through the fallback unchanged.
For a single-step `GenerateText` call, inspect:

```go
fmt.Println(result.Response.Provider)
fmt.Println(result.Response.ModelID)
```

A multi-step request can use a different candidate for each step. Inspect every
step after completion:

```go
for _, step := range result.Steps {
	fmt.Println(step.Response.Provider, step.Response.ModelID)
}
```

`StreamTextResult.Response()` blocks until orchestration completes and returns
the last step's response. `Steps()`, `OnStepFinish`, and `StreamFinishStep`
provide per-step response metadata.

The fallback model's own `Provider()` and `ModelID()` methods identify the first
candidate. Step-start model metadata also identifies that first candidate.

Serving identity is reliable only when the provider emits response metadata. If
it does not, the response provider is empty and the model ID defaults to the
fallback model's first candidate. Candidates that share the same response
identity also cannot be distinguished from the final result. Candidate-specific
middleware provides attempt-level identification in these cases.

The fallback result exposes no selected-candidate index, attempt list, or
`UsedFallback` flag.

## Resolve provider-oriented model IDs

A `ProviderRegistry` routes IDs such as `bedrock:model-id` to a registered
provider factory:

```go
models := registry.NewProviderRegistry(map[string]registry.Provider{
	"bedrock": bedrock.NewProvider(bedrock.WithRegion("us-east-1")),
})

model, err := models.LanguageModel(
	"bedrock:us.anthropic.claude-haiku-4-5-20251001-v1:0",
)
```

Use a registry when server-side configuration or requests already carry a
provider/model construction ID. Registry middleware can wrap every resolved
model in one place.

## Expose a restricted model namespace

`NewCustomProvider` maps application-visible names to constructed models:

```go
models := registry.NewCustomProvider(
	registry.WithLanguageModels(map[string]provider.LanguageModel{
		"fast":    fastModel,
		"quality": qualityModel,
	}),
)

model, err := models.LanguageModel("quality")
```

A custom provider with no fallback provider rejects unlisted IDs, creating a
model allowlist. Apply the same authorization policy to model listing and
resolution.

`registry.WithFallbackProvider` delegates unresolved model IDs to another
provider. `fallback.Model` handles failures that occur while calling an already
resolved model.

## Reference

- [`fallback` package](https://pkg.go.dev/github.com/grafana/ai-sdk/fallback)
- [`registry` package](https://pkg.go.dev/github.com/grafana/ai-sdk/registry)

---

← [Retry and timeout](retry-and-timeout.md) · [Docs index](../README.md) · [Middleware →](../middleware/overview.md)
