# Design

## Context

The pinned Vercel baseline is `ai` 7.1.1 (`768cd3ac`). The coverage map classifies mounted inbound Chat and Messages as matching-dialect SDK conformance, not upstream UI parity. This change is local harness plumbing; it changes no upstream contract or acquisition format. The official Node references remain `openai` 7.65.0 and `@anthropic-ai/sdk` 1.14.0.

## Decisions

- Keep selectors, directory and file admission order, credential semantics, request checks, and continuation and comparison explicit. Share only the predicate for extra files, the screened read, and the manifest pin lookup. Keep the fresh/unchanged check immediately before acquisition.
- Import protocol code at its selected call sites. Keep `generateCases` responsible for selection, replay orchestration, freshness and atomic writes; it serializes the result without knowing its shape.
- Keep audit/discovery, mounted client bindings and required CI enrollment explicit. Do not add an adapter registry or make new protocols part of CI automatically.

## Verification

Check that each profile still takes its existing CLI path if loading the other SDK fails. Run recorder preflights and rejection controls without provider network, check expectations for exact and whole selections, and run the full mounted inbound lane against unchanged recordings and pins.
