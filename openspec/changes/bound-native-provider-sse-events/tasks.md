# Tasks

## 1. Regression evidence and shared framing

- [ ] 1.1 Add synthetic native transport regressions and confirm they fail before the fix: large Responses completion with usage, large Anthropic event, per-provider overflow, and a valid event beyond the startup threshold.
- [ ] 1.2 Add named event support to the existing bounded reader. Verify event names, blank versus absent data, retained-name budget, and unchanged data-only reader behavior.

## 2. Native provider integration

- [ ] 2.1 Decode OpenAI and Anthropic response bodies with the shared reader and their respective limits. Verify standard SSE on both paths, one error on overflow, no following frames, one body close, cancellation, and unchanged raw and error classification tests. Verify Mantle and Vertex through the provider adapters.
- [ ] 2.2 Turn startup budget exhaustion into ordered stream handoff. Test both thresholds, raw on/off, initial provider errors, and a failure arriving after handoff.
- [ ] 2.3 Document migration from vendor framing registrations. Verify both provider guides identify the HTTP transport customization boundary.

## 3. End-to-end verification

- [ ] 3.1 Parse the restored Responses lifecycle through the pinned TypeScript SSE client and verify the assembled message.
- [ ] 3.2 Run builds, vet, lint, provider/race tests, cross-language integration, and the pinned parity checks. Confirm all recorded inputs and snapshots remain unchanged.

## Workflow follow-up

- Archive the change and verify the resulting specs before publishing.
