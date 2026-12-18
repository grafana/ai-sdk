# Tasks

## 1. Request retention

- [x] 1.1 Reproduce default body retention on full-stream step starts and collected results with a focused Go test.
- [x] 1.2 Implement request-body and message opt-ins; verify direct streaming, generation, Agent overrides, prepared continuation snapshots, raw chunks, and unchanged middleware capture.
- [x] 1.3 Make existing transport assertions opt in, document migration, and record the unary response-body boundary in the existing baseline gap.

## 2. Verification

- [x] 2.1 Run build, vet, lint, touched-module tests, parity checks, and strict OpenSpec validation.

## Workflow follow-up

- Archive the change so its requirements are present in the main specs, then verify the archived result.
