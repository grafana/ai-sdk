## Decisions

- Compare receipt from the official SDK, not HTTP headers or process completion. A per-exchange signal releases the upstream hold. Timeouts, disconnects and late signals cannot satisfy the check.
- Frame only legacy inputs and write SSE events in order. Preserve the original SSE bytes, including comments and line endings, and do not start a hold for comment-only frames or unary responses.
- Keep response status and allowlisted headers aligned by input order. Existing bodies and expectations do not change. Synthetic faults and the buffering control belong in focused tests, not recorded inputs.
- Remove the race runtime's exit sleep for the fixture plugin and its host; retain race instrumentation, failure on a race and graceful shutdown.

## Upstream alignment

Pinned `@ai-sdk/provider-utils` 5.0.92 dispatches complete SSE events and skips the Chat `[DONE]` sentinel. `@ai-sdk/openai-compatible` 3.0.105 and `@ai-sdk/anthropic` 4.0.120 emit response metadata from the opening Chat and Messages events. Mounted replay adds timing evidence to the Gateway-specific coverage, not a new provider or UI parity claim. The direct SDK reference remains unchanged.
