## Context

This change is the terminal increment of #1048 in the approved Gateway compatibility test plan. The recorded-success oracle from #1246 requires completed responses and must not be broadened by weakening its assertions.

The registered `@ai-sdk/openai@4.0.133` import `openai-error.1` sends `created`, `in_progress`, a nested quota `error` and `failed`, with no output. In the same upstream version, the provider adapter treats that trace as a nonretryable startup 429. Native SDK behavior is not the provider adapter's behavior; the plain wire is a separate observation.

## Goals / Non-Goals

- Compare independent wire and SDK signals at the mounted namespace POST boundary using the exact SDK pins and the local platform test host.
- Prove redaction and terminal cardinality, and distinguish a premature transport end from an explicit native failure.
- Do not change existing routes or codec behavior, claim other methods or end-to-end hosted Grafana, or create native recordings.

## Decisions

1. Run the imported tape unchanged as native JSONL framed for SSE by the existing replayer. Assert native identity, timestamp, model and nested error separately from the public model and fixed Gateway mapping.
2. Use focused loopback fault scenarios for late failure, incomplete events, truncated transport, caller cancellation and the test host's declared deadline. Assert backend connection cancellation before host teardown. If a native transport drops while the public request remains live, a Gateway-generated failure is not a native terminal.
3. Run mounted imported and synthetic checks from the required Responses invocation. Reuse its race/TLS build and run a fresh terminal host, with separate evidence from the recorded-success inventory.
4. Expose a mounted replay entry point taking the validated bytes and request from the #1176 loader. A caller above the recorder integrates those interfaces after tooling and acquisition land, with no synthetic fallback.

## Risks / Trade-offs

The real route requires a race/TLS test build. Reuse one local test host across terminal cases, with per-call native expectations. Deadline checks use an intentionally held connection and require bounded cleanup; a client's transport/SDK may end differently from the underlying wire. An SDK that resolves an in-progress snapshot does not prove that a terminal occurred.
