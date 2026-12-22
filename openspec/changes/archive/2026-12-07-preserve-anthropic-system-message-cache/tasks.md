# Tasks

## 1. Reproduction and upstream evidence

- [x] 1.1 Extend synthetic caller cases and call-level options plumbing, generate pinned Anthropic requests, and demonstrate Go replay failures for both missing behaviors.

## 2. Conversion and option

- [x] 2.1 Implement per-source last-change cache placement and verify addition/removal, text, TTL, limit, consecutive-source and Vertex cases in request tests.
- [x] 2.2 Add the typed placement option with godoc and verify typed/raw, nil/false/true, initial/late, direct/Vertex/Foundry unary and stream behavior.

## 3. Integration validation

- [x] 3.1 Run Anthropic tests/race/vet, synthetic replay and parity-check; record exact passes and limits.
- [x] 3.2 Review final diff against pinned source and validate the OpenSpec change strictly.

## Workflow follow-up

- Archive the validated change before publishing a draft PR.
