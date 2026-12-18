## 1. Conformance

- [x] Generate pinned TypeScript snapshots for empty, blank, padded JSON, and malformed arguments; reproduce the mismatch in Go before changing runtime code.

## 2. Implementation and verification

- [x] Preserve raw unary and accumulated stream arguments; emit the required string on serialized tool-call parts.
- [x] Verify core execution, provider replay, and affected request and part snapshots.
- [x] Preserve native Gateway Chat no-argument output with strict-schema and lifecycle checks; verify provider-backed UI errors for unavailable tools.
- [x] Preserve no-argument tool-use objects for completed unary Messages output.
