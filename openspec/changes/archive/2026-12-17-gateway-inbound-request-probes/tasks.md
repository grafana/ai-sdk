## 1. Request-only comparison

- [x] Probe every recorded Chat and Messages continuation through both pinned SDKs without rebuilding assistant fields.
- [x] Validate Chat inputs against the pinned OpenAPI request schema and type-check Messages inputs against the pinned SDK types.
- [x] Collect and report the observed native field behavior before pinning expectations.
- [x] Pin approved support boundaries, native mappings, and exact expected failures.

## 2. Verification

- [x] Verify offline replay, regressions and Gateway lint.
