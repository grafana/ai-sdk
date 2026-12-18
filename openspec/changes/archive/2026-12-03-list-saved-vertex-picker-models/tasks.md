## 1. Implement

- [x] 1.1 Reuse the named authenticated writer action and Vertex listing transport. Return bounded, safe, mapped bare IDs and existing status outcomes.
- [x] 1.2 Replace static suggestions with the saved model listing. Keep manual input and avoid probes on save, arrival or keystrokes.

## 2. Verify

- [ ] 2.1 Verify red/green listing and UI tests, cancellation, rotation, command, parity, and static checks.
- [ ] 2.2 Verify the Grafana API/UI tests execute in CI with the fake provider, including no model request on picker open, refresh or failure.
