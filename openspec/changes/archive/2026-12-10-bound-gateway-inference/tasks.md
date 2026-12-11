## 1. Shared inference budget

- [x] 1.1 Parse the positive inference request budget with a default and secret-safe errors; verify defaults and overrides in settings tests and document operator configuration.
- [x] 1.2 Derive one deadline before selection and preserve cancellation and timeout through setup, invocation and stream reads; verify with timed selection, fallback and stream tests.

## 2. Streaming commitment

- [x] 2.1 Flush Chat and Messages headers after accepted stream setup; check header timing and terminal event framing over the plugin route RPC with a deterministic upstream.

## 3. Verification

- [x] 3.1 Validate OpenSpec and run repository checks and cross-language tests for the unchanged event contract.
