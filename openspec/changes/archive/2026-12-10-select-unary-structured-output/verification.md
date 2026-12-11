# Verification: select-unary-structured-output

## Summary

| Dimension | Status |
| --- | --- |
| Completeness | 7/7 tasks complete; all 5 requirements mapped |
| Correctness | All 8 scenarios covered by focused tests, existing core tests and source inspection |
| Coherence | Registered upstream behavior preserved with the documented stream-collecting Go boundary |

## Evidence

- `provider/language_model.go`: optional `*string` retains absence versus explicit empty selection. Go JSON and ProviderWire/client tests cover both.
- `providers/openai/convert_request.go` and `convert_response.go`: selection is enabled only by JSON call options, uses the last final-answer message, joins text and refusals, and leaves the existing content conversion intact. Eleven response cases across four formats verify full content, annotations, metadata, finish reason, usage and raw response preservation. Mantle public-call tests verify the shared adapter.
- `middleware/extract_json.go` and `extract_reasoning.go`: same transforms apply independently to content and selected text; 21 presence/transform combinations cover custom transforms, no tags, separators, initial reasoning, empty, absent and passthrough results.
- `ai-gateway/providerwire/v4/response.go`, schema and `providers/grafana/response.go`: optional field preserved, non-string/null rejected, invalid server UTF-8 rejected. Real-handler TypeScript and Go client tests cover absent, empty and nonempty selection; pinned TypeScript generateText parses the selection while retaining full generated text.
- `generatetext.go`: Go GenerateText still calls StreamText. No stream implementation or frontend chunks changed; the full root race suite passes. Existing stream collection is documented in the provider guide and `generate-text-collects-stream` baseline entry.

## Validation

- Conformance-first red: exact imported phase JSON replay with JSON request options failed on pre-fix Go with missing `structuredOutputText`; the same replay passes after the fix.
- Input bytes match `packages/openai/src/responses/__fixtures__/openai-phase.1.json` in registered commit 768cd3ac4d4940cfe989a32d48dd3701d2ab835e. Expectations generated with the registered TypeScript package pins.
- Full `AI_SDK_UPSTREAM_ROOT=<registered checkout> mise run parity-check` passed: baseline, fixture inventory, provider shape, ProviderWire contract and entire Go conformance suite.
- Root, OpenAI, Grafana client, Mantle and ProviderWire affected tests passed with race detection. Vet and golangci-lint passed on each affected package/module; lint reported zero issues.
- `mise run lint-docs`, strict change validation and diff checks passed.

## Limits and findings

No critical findings, warnings or skipped checks for the specified unary scope. Tests are offline: the unchanged phase fixture contains prose and proves selection, not valid JSON generation or live provider acceptance. Synthetic edge cases are focused tests, never recorded provider inputs. This does not change high-level Go structured-output parsing or claim a new streaming capability. No live provider, AWS or deployed Gateway calls were made.

## Publication revalidation

On 2026-12-10, rebased by fast-forward onto current main `53bc3ab8` (Bedrock options refactor #1029), without conflicts. Full `mise run parity-check` and the complete Bedrock/Mantle race suite passed again on this integrated base.
