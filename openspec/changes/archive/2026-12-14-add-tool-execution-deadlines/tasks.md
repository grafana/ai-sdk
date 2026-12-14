# Tasks

## 1. Regression evidence

- [x] 1.1 Add deterministic root tests for override/default/absence, independent concurrent deadlines, and parent cancellation.
- [x] 1.2 Cover queue admission, preapproved calls, preliminary output and callbacks, and settings isolation across Agent and generate calls.
- [x] 1.3 Reproduce model timer leakage at provider finish, error, and closure. Add paired Go and pinned TypeScript UI stream evidence for a timed-out tool.

## 2. Implement and verify

- [x] 2.1 Extend timeout configuration and scope contexts to local execution. Stop model output timers at the provider response boundary.
- [x] 2.2 Document tool cancellation, scope, and interaction with total and step budgets.
- [x] 2.3 Run root and integration build, vet, lint and tests, including root race tests and registered parity checks.
