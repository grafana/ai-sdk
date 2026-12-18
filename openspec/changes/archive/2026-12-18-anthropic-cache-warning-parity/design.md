## Context

Registered @ai-sdk/anthropic 4.0.120, vercel/ai 2c6308e770ace7cbce9d83e953e123571b5119ba: get-cache-control.ts and convert-to-anthropic-prompt source/tests. Upstream increments eligible breakpoint attempts even after four, and uses thinking block or redacted thinking block context names.

## Decisions

Keep the shared validator and existing cache eligibility. Carry the reasoning context into validation; signature wins over redacted data as in conversion. Increment eligible attempts before rejecting. Compare feature/details for unsupported warnings alongside warning type/message in synthetic request fixtures. Focused provider tests cover mixed tools/messages. Upstream validates messages before tools; Go validates tools first. Changing which annotations survive would expand the warning-only scope, so the existing ordering difference is recorded in PARITY.md.

## Risks and limitations

Warning text is observable and intentionally changes to upstream. Existing unsigned-reasoning acceptance is unchanged. Synthetic caller prompts and stub responses do not claim live provider acceptance. No new provider recordings.
