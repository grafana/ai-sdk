## 1. Operator catalog

- [x] Validate Foundry settings, credentials and listed targets before readiness.
- [x] Construct Foundry candidates with the shared Anthropic adapter and bounded client; keep routing and response identity separate from the deployment name.

## 2. Evidence and documentation

- [x] Cover unary and streaming on each inbound route through the plugin host, mixed-provider fallback, credential isolation, and local startup rejection.
- [x] Document the configuration, limits, and routing and identity choices in the Gateway docs.
- [x] Run the relevant Go, TypeScript, and OpenSpec checks.
