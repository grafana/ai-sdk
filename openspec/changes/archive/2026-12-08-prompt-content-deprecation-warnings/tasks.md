# Tasks

## 1. Prompt diagnostics

- [x] 1.1 Add failing focused GenerateText/StreamText tests for typed aliases, exact upstream wording/order, canonical request preparation, missing URL media types, retries, per-step prompts and caller isolation; implement until these tests pass.
- [x] 1.2 Preserve strict JSON rejection with boundary tests and record unsupported legacy image/ID forms plus the Agent default-limit diagnostic in upstream.yaml; validate baseline metadata.

## 2. Integrated verification

- [x] 2.1 Run root tests, race-focused tests, vet, parity-check and strict OpenSpec validation; report any external validation blocker without claiming that gate passed.
