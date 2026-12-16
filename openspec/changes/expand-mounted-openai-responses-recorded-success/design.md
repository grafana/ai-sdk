## Context

The reference for the legacy recordings is `@ai-sdk/openai` 4.0.133 at the registered Vercel baseline. The reader clients are the separately pinned official Go v4 and Node OpenAI SDKs. The Gateway codec, not the entire OpenAI API, owns the mounted contract.

## Decisions

- Exercise multiple calls in one recorded turn and a four-turn chain. Pair each continuation result with its observed call ID, using the recorded result as the application input. Require the expected native history independently of the SDK comparison.
- Check the SDK delta feed and the Node raw SSE copy against the item lifecycle, then compare the normalized direct and mounted event order, fragments, items and usage. Generated response and item IDs are path-local; tool call IDs are not interchangeable. The codec omits encrypted reasoning data in public output and drops reasoning items in provider prompt history.
- Validate each structured output with the exact recorded native format. Bind array/choice schemas to their registered declarations, and treat unrestricted JSON objects separately from strict schemas.

## Limits

The parallel tape has serial item lifecycles with one argument fragment per call. It is evidence of two sibling calls and their results, not simultaneous or out-of-order event production. The chain supplies authentic fragmented arguments. Mutation controls are evidence of rejection by the harness, not additional provider recordings.
