## Context

Pinned Vercel AI SDK `ai@7.1.1` (`768cd3ac`) limits streaming execution through `executeToolsFromStream` and uses `mapWithConcurrency` for batches including resumed approvals. It rejects explicit limits below one, defaults to unlimited, and restores approved calls to assistant history order. Compared with `ai@7.0.143`, its concurrency tests are unchanged; approval replay deduplication and signature policy changed independently.

Both SDKs start execution after the model call ends. Upstream resolves local approvals as tool calls arrive; Go resolves them as a batch after provider streaming, using its shared execution and event path for fresh and resumed calls.

## Decisions

- Use `WithToolCallConcurrency(int)` on both entry points and as an agent setting or call override. An explicit zero is invalid, distinct from omission. Go reports input errors through its existing generation-error paths.
- Preserve Go's approval response order for local policy revalidation and denial emission. Restore the surviving approved calls to model order for execution. Upstream sorts approvals before revalidation; Go keeps scheduling separate from authorization so stateful policies cannot select a different approved tool when callers adopt the scheduler.
- Workers claim the next eligible call in order; with more than one slot, goroutine scheduling can interleave callback entry. Reuse the same worker pool for streaming and single-result tools. The execution boundary is where a future per-tool timeout can start without charging time in the queue.
- Keep preliminary and final events flowing through the existing serialized emitter. Record by input index, ignoring unstarted calls on cancellation. Running tools receive the parent context and must cooperate with cancellation. Cancellation during approval resumption preserves outcomes already produced and aborts before invoking the next model.
- Do not change the existing Go approval batching or step-result ordering deviations. For resumed approved calls, Go stores results in model-call order; upstream streaming appends them in completion order. The new scheduling control is a parity-preserving Go adaptation. Resumed approval replay deduplication is independent of scheduling and is not changed here.

## Verification

Exercise blocked tools with synthetic core tests: provider records do not capture local execution timing. Validate opted-in and default completion order with schema-parsed UI streams. This does not establish new provider-boundary conformance.
