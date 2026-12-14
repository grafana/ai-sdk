# Tasks

## 1. Model capability routing

- [x] 1.1 Add failing request scenarios for all three Anthropic and regional Converse model IDs, then align thinking, sampling, forced tool choice and JSON response routing; verify the full provider test suites, including older model controls.

## 2. Anthropic computer toolset

- [x] 2.1 Add failing declaration, unary, streaming and history replay tests against pinned upstream behavior; implement the provider tool mapping and reject unavailable members or malformed inputs.
- [x] 2.2 Test standard tool chunks and assembled messages through the pinned TypeScript UI parser; document the offline evidence boundary and provider configuration.

## 3. Verification

- [ ] 3.1 Validate OpenSpec and run module build, vet, lint and tests, cross-language integration and parity checks; review and fix the current diff.
