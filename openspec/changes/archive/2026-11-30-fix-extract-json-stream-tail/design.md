## Context

The default `ExtractJSON` stream transform trims a fixed window at text-end. If a closer is followed by many spaces it escapes that window. A byte-count cut can also create invalid UTF-8 from otherwise valid provider text, which is lost when individual chunks are JSON-encoded.

## Goals / Non-Goals

- Match the streaming suffix behavior of `extractJsonMiddleware` from `ai@7.0.179` (source commit `9b8c25e582bb2ca97e459ba3f8f6b325cb9dfb22`).
- Do not change opening-fence handling, the whole-block transform used when prefix detection is unresolved at text-end, unary transformation, missing-start passthrough, or custom transforms. Do not repair malformed JSON or already malformed UTF-8.

## Decisions

- Retain trailing whitespace, up to three adjacent backticks, and whitespace immediately before those backticks. If more text rules out the candidate, emit the confirmed content without altering internal whitespace or backticks.
- In the incremental phase, use the pinned ECMAScript whitespace class both when finding a candidate and at text-end. The unchanged whole-block fallback (for example, a triple-backtick opener with no newline) still uses Go's unary whitespace rules and can differ from the pin for Unicode tails.
- Examine suffix boundaries by rune. A chunk containing only trailing whitespace extends an existing candidate; do not rescan previously held bytes on every such delta. A candidate can grow with trailing whitespace, which must be retained until the middleware knows whether it is content.
- Check per-ID text, lifecycle, and wire integrity, not arbitrary intermediate delta sizes. Replaying synthetic text parts covers the middleware and Go-to-TS SSE path, not any live provider.
