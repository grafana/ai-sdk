# Tasks

## 1. Composed cancellation

- [x] 1.1 Add context-aware constructor/writer context and callback flag, first demonstrate regression tests fail, then pass partial-output, full-buffer, blocked merge, pre-cancelled and normal completion cases.
- [x] 1.2 Preserve producer error/abort and assembly failure precedence; verify deterministic callback-count tests and race tests.
- [x] 1.3 Document opt-in API and cooperative source cancellation in godoc and the HTTP guide; verify existing constructor tests remain green.

## 2. HTTP and frontend behavior

- [x] 2.1 Verify real HTTP request cancellation releases the producer and a write failure alone does not set the flag.
- [x] 2.2 Add a deterministic integration scenario using pinned UI schema parsing and React cancellation, and run its Vitest tests.

## 3. Combined validation

- [x] 3.1 Run root tests, race tests, vet/lint, parity-check and OpenSpec validation, recording any environment limits without substituting fixtures or credentials.
