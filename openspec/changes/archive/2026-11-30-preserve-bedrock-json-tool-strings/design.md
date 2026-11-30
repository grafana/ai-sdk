## Context

The pinned Bedrock adapter puts `JSON.stringify(part.toolUse.input)` directly in a unary text part. Comparing parsed JSON alone misses property order and number spellings that callers can see.

## Decisions

- Keep the ordered decoder and numeric formatting. A map or compaction of the raw input would change observable bytes, including how duplicate and index-like keys and numbers are rendered.
- Use Go's `jsontext.AppendQuote` for keys and values. Its minimal quoting leaves real separators as characters and escapes literal backslashes directly, so there is no replacement pass. The existing JSON decoder supplies valid UTF-8 strings to the formatter.
- `encoding/json/jsontext` is available by default in the module's minimum Go version (1.27.3). The package is unavailable if the toolchain explicitly disables JSON v2 with `GOEXPERIMENT=nojsonv2`.
- Use a synthetic Converse response with the real unary adapter in Go and pinned TypeScript. No recorded or imported fixture is changed.

## Non-Goals

No shared canonicalizer, broader overhaul of JSON number or Unicode handling, change to response acceptance rules, or change to Anthropic's ordered raw-member operations or Bedrock's stream and instruction-mode extraction.
