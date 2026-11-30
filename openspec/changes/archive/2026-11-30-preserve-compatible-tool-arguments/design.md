## Reference

At the registered upstream baseline (`9b8c25e58`, `@ai-sdk/openai-compatible` 3.0.94), the unary adapter copies `function.arguments` and the shared stream tracker copies the accumulated string at flush. Core validates an empty object for blank input and parses nonblank input.

## Decisions

- Forward the decoded Chat argument string, or the concatenation of the streamed string fragments, without trimming, parsing, or replacing it.
- Keep `StreamPart.Input` a Go string. Emit the required `input` key when serializing an empty tool call without changing other part types.
- Leave Chat request conversion and the core execution default unchanged.
- The native Gateway Chat adapter bypasses core and requires completed arguments to be objects. Preserve its no-argument output convention without mutating provider parts: default present blank unary input only for complete output, or an empty stream final with no argument bytes and a matching lifecycle. Do not repair malformed output, mismatches, or nonempty whitespace fragments. Apply the same strict schema checks after normalization.
- The native Messages unary adapter also requires a tool-use input object. Normalize present blank arguments only for a tool-call finish; keep missing, partial blank and malformed input invalid. Messages streaming already starts tool-use blocks with an object, so it needs no normalization.

## Evidence

Use synthetic loopback responses and generate focused snapshots with the pinned TypeScript packages. Compare direct provider parts separately from core tool inputs and executor inputs. Replay existing recorded and imported fixtures unmodified. Synthetic replay does not establish what live providers send.
