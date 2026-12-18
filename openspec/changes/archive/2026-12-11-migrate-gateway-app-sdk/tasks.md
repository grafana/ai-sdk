# Tasks

## 1. Manifest generation

- [x] 1.1 Reproduce the launcher byte-for-byte in two disposable scaffolds using the pinned official create-plugin command and record their matching digests in the design. Import only the matching generated launcher; verify it still compares byte-for-byte with both scaffold outputs.
- [x] 1.2 Run generation from the existing CUE source without a binary override, verify the official checksummed CLI version matches the resolved runtime, and inspect the generated diff for public contract changes. Add the resolved-version check to candidate packaging validation and retain the generated-output drift failure; verify a mismatch fails independently of an output diff.

## 2. Plugin host compatibility

- [x] 2.1 Use relocated Plugin SDK environment constants and retain platform environment handling. Run Gateway auth and configuration coverage for canonical and legacy keys, mixed-source rejection, malformed keys, and idle/insecure startup refusal.
- [x] 2.2 Preserve idle v2 token refusal on all previously guarded RPCs with an idle-only handler middleware. Test that the guard refuses token-bearing calls without dispatch and leaves tokenless calls alone; prove the executable returns healthy for tokenless idle health, refuses token-bearing idle health, and still authenticates configured v2 health. Keep the fixed Gateway idle diagnostic and test startup with an unrelated inherited runner selection.
- [x] 2.3 Update the in-process host to use the SDK's real v3 unary and stream interceptors. Exercise configured success and malformed/missing/out-of-scope token refusals for v3 route and admission through the executable and in-process host; keep the idle route and admission refusals and confirm no handler work on rejection.

## 3. Candidate integration

- [x] 3.1 Verify selected synchronized App SDK modules and unchanged security floors, first-party versions, and local replacement boundaries. Run the Gateway source suite, module policy, pinned parity and cross-language integration checks; record any commands blocked by the local environment without bypassing it.
- [x] 3.2 Review the exact change, including regenerated output and runtime auth. Verify architecture/glossary accuracy and include coverage for both process and in-memory host paths. Record findings and required hosted candidate checks separately from local evidence.

## Workflow follow-up

- Validate and archive the change when its requirements and implementation evidence are verified. The archived spec deltas and code must stay together.
- Verify exact-head candidate-source CI, race, module resolution, pinned parity/conformance, integration, plugin generation/build/package validation and end-to-end checks. Do not use prior checks or source-only module replacement tests as evidence of published consumption.
