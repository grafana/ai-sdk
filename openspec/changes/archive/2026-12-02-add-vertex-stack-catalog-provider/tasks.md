# Tasks

## 1. Schema and admission

- [x] 1.1 Verify the shared operator Vertex candidate and registered baseline on the implementation base. Add CUE fields and regenerate the Go, TypeScript and manifest artifacts with the pinned kind generator.
- [x] 1.2 Extend `stackcatalog` parser and admission tests: public shape, forbidden endpoint/auth options, inline validation, ordinary omissions/unchanged names, rotate, type-change replacement, explicit removal, foreign reference denial, safe 400s, and no provider I/O on writes.
- [x] 1.3 Test Vertex blocklist literal and resolved-ID conflicts for listed primary/fallback and qualified invocation, including explicit `gateway.models`; prove a real resolver pair, case, prefix, different version and different instance behavior, and unchanged other providers.

## 2. Request-scoped serving

- [x] 2.1 Wire the named provider’s authorized decrypted value into the shared explicit-key candidate. Use typed reconstruction and fixed Google OAuth, with no new endpoint override or fallback credential source.
- [x] 2.2 Extend `service/stack_catalog*_test.go`: only construct selected candidates; exercise namespace/operator collision, concurrent catalogs with identical provider/model names, key rotation while the old bearer is unexpired, safe missing/invalid key handling, cancellation, and existing fallback before and after SSE commitment.
- [x] 2.3 Test signed synthetic exchange and unary/SSE Vertex HTTP boundaries, including OAuth rejection responses with secret echoes vs ordinary native inference successes/errors. Assert no credential material in public error evidence, logs, metrics or Agent Observability. No private physical attempt records.
- [x] 2.4 Keep configured discovery and qualified invocation independent of inventory. Assert health and available-models are not checked for Vertex and no probe is attempted by them or discovery.

## 3. Plugin and platform evidence

- [x] 3.1 Extend `ai-gateway/test/providerwire-v4/gateway-command.test.ts` with the launched plugin and pinned Go/TypeScript clients. Use only tagged fake token and model transports; verify actual account and model on unary, incremental SSE and next request after a saved edit.
- [ ] 3.2 Run the saved Vertex role and CRUD scenario in `ai-gateway/tests/catalog-vertex.spec.ts` against running Grafana. The test is implemented but has not been run against Grafana here. It checks permitted and denied actions, catalog discovery and route entry, names-only reads/list, and credential retention, rotation and deletion. The protocol host does not prove Grafana permissions.
- [x] 3.3 Document the saved Vertex API fields, write-only lifecycle and listing limitations. Validate the OpenSpec change and generated artifacts, run Gateway race and launched-plugin tests, and run registered parity checks. Keep synthetic tests out of recorded conformance fixtures.
