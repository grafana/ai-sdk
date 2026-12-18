## Context
Registered @ai-sdk/anthropic 4.0.120 source and tests at its exact package tag match the registered shared commit 2c6308e770ace7cbce9d83e953e123571b5119ba. prepareTools forwards allowedCallers when defined; all six schemas accept only three caller strings. Upstream tests cover direct-only and omission.

## Decisions
Reuse strict string-array decoding, validate the caller enum, and populate the six generated AllowedCallers fields. Non-nil empty slices preserve empty arrays. This is a parity-preserving Go adaptation fixing an implementation bug.

## Evidence
Pinned TypeScript synthetic request vectors independently verify the same caller values and errors. Synthetic Go HTTP request tests cover generate and stream, every tool version, direct-only, both code execution versions, empty arrays and invalid/null inputs. Existing tests cover omission, beta headers and other arguments. Vertex web_search_20250305 uses the same request assertions. No synthetic response is labeled a recording. Existing provider adapter coverage remains mixed in PARITY.md; no live provider acceptance is claimed.

## Risks
No new beta is added: upstream adds none for web-tool caller restrictions. Foundry shares conversion; its existing suite is run but no new live Foundry or Vertex test is claimed.
