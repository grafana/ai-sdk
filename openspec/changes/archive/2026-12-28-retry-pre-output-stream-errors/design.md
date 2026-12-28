## Context

The reference is `stream-text.ts` and its "pre-output stream retries" tests at vercel/ai `2c6308e7` (`ai@7.1.5`).

## Decisions

- Only stream start, response metadata and raw parts may precede a retry. Every other part, including unknown types, counts as output, as upstream does.
- One counter covers request and stream retries. A later request retry continues the backoff.
- Retry delay headers come from the failing attempt's error, else its response headers.
- A discarded attempt emits no step content, `OnError` or `OnChunk` error. Its context is canceled and its stream drained.
- Raw parts of a discarded attempt have already been forwarded, matching upstream. Go's provider contract has no ping part.
- A wrapper such as `fallback` that turns a stream error into a setup error is retried as a setup error, so this loop does not retry one failure twice.

## Risks

- A provider may bill a discarded attempt; its usage is not added to the step.
