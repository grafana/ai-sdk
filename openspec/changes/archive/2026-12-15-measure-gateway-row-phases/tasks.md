# Tasks

## 1. Measure existing operations

- [x] 1.1 Time actual SDK child execution and packaged replay controls, comparison, and log retrieval. Verify elapsed boundaries and omitted fields with controlled clocks and existing failure/cancellation cases.
- [x] 1.2 Time inbound teardown and comparison without changing existing clocks or diagnostics. Verify teardown stays separate and unsuccessful turns retain observed child time.
- [x] 1.3 Verify both existing compatibility preview consumers ignore added timing evidence and expose no new fields.

## 2. Check the change

- [x] 2.1 Run the offline Gateway harness and TypeScript checks, validate the OpenSpec change, and review the scoped diff.

## Workflow follow-up

- Sync and archive the verified conformance-testing requirement.
