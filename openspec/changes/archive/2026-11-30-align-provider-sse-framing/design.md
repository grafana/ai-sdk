## Decisions

- The shared Go framer preserves data bytes for provider payload validation, dispatches only at a blank line, and leaves JSON and lifecycle policy to the provider.
- The pinned TypeScript parser defers a final bare CR. Go follows the standard; the recorder conservatively requires a final LF-terminated blank line, a completed identity HTTP response, and a successful SDK run. It doesn't reparse the body or infer provider finish semantics.
- Replay sends raw SSE body files verbatim and continues to frame legacy JSONL files. Neither provider event limits nor Bedrock formats change.
