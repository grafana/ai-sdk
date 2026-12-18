# Tasks

## 1. Order provider tools

- [x] 1.1 Add shared and step-specific tool order configuration; check captured provider calls for defaults, partial orders, and active subsets.

## 2. Prepare finalized inputs

- [x] 2.1 Generate a pinned upstream core UI fixture and confirm the Go replay fails before wiring hooks.
- [x] 2.2 Implement repair, refinement, cancellation and shared option forwarding; check validation, invalid calls, lifecycle, and matching continuation history across entry points.
- [x] 2.3 Verify a signed approval resumes with the final input without re-running hooks; document the approval parity gap.
- [x] 2.4 Exercise the finalized input over SSE with the frontend schema and message assembler, and document how applications use the hooks.

## 3. Verify the change

- [x] 3.1 Validate OpenSpec and run candidate build, vet, lint, Go tests, parity and integration checks; report any environment-blocked checks separately.
