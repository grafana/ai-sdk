# Tasks

## 1. Core transformation

- [x] 1.1 Add failing core regressions for ordered expansion, filtering, buffering, tool projection and original execution, stop, flush, cancellation, and error.
- [x] 1.2 Implement streaming-only transform composition and projected results, verified by the core regressions and existing default-behavior tests.
- [x] 1.3 Implement opt-in smoothing; verify word/line/custom detection, delay cancellation, metadata boundaries, and ping handling.
- [x] 1.4 Document stream transforms and add a deterministic frontend schema/assembly scenario covering transformed text and a local tool result.

## 2. Verification

- [x] 2.1 Verify build, vet, lint, affected-module tests, race tests, integration, parity, and strict OpenSpec validation; run the independent review loop.

## Workflow follow-up

- Archive the completed change and validate the resulting capability before publishing the draft.
- Verify Gateway process tests in hosted candidate CI; the local sandbox cannot negotiate the plugin-process handshake.
