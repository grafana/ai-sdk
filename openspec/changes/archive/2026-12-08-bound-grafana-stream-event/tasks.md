# Tasks

## 1. Event bound

- [x] 1.1 Add focused synthetic event-bound regressions and reproduce the missing production limit before implementation; cover exact/over bounds, incomplete lines, multiline data and UTF-16 accounting.
- [x] 1.2 Implement the private fixed backstop and terminal protocol-error mapping; verify reader and model tests, cancellation/leak tests and public-surface checks pass.
- [x] 1.3 Update godoc, Gateway guide and parity evidence; verify documentation and changed specification validation.

## 2. Integration proof

- [x] 2.1 Add a deterministic Go-to-TypeScript scenario for oversized-event termination and verify parsed UI chunks and assembled output.
- [x] 2.2 Run Grafana race/vet checks, frontend integration and the parity suite; record any baseline/environment failures accurately.

## Workflow follow-up

- Synchronize and archive the completed change, then prepare the authorized draft PR after ownership and competing-work rechecks.
