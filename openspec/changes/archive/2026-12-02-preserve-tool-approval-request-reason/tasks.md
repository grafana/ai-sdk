## 1. Reproduction and implementation

- [x] 1.1 Add a provider-independent UI regression and confirm failure before the fix.
- [x] 1.2 Propagate request reason through orchestration and every response projection.
- [x] 1.3 Cover StreamText, GenerateText, no-reason omission, automatic decisions and unchanged signatures.

## 2. Cross-language verification

- [x] 2.1 Add deterministic Go scenario and schema-parsed frontend requestReason/history assertions.
- [x] 2.2 Run focused and root Go tests, test-integration and parity-check; record actual evidence and limits.
- [x] 2.3 Validate and archive the OpenSpec change.
