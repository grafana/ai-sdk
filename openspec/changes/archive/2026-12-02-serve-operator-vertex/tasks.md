## 1. Confirm the SDK base

- [x] Verify the refreshed Anthropic branch head and registered client
  baseline before implementation. Confirm constructor ordering, no implicit
  SDK retry, Google destination/transport, and bounded token wait/refresh.
  Coordinate any prerequisite gap before changing Gateway code.

## 2. Extend the operator path

- [x] Add strict operator-only Vertex fields and pre-readiness validation for
  both auth modes; use the shared bounds and SDK key validation. Test valid
  settings, missing/ambiguous/foreign fields, bad IDs/location/model path,
  invalid keys/token destinations, and no startup prompt or secret leakage.
  Negative controls: unknown provider type, missing key reference or value
  for each existing API-key provider, and rejection of `vertex` in saved
  catalog/BYOK configuration while those account sources lack Vertex support.
- [x] Construct Vertex candidates in the existing catalog and factory;
  preserve account access, configured provider slug and native response
  identity. Reuse attempt translation for both ingress adapters.
- [x] Add narrow consumed-option/header policy, preserve existing native
  warnings and non-consuming namespace behavior, and document/test both
  refused and harmless cases without changing other providers.

## 3. Prove the behavior without live credentials

- [x] Reuse the authenticated plugin harness and fake TLS token/model
  endpoints. Verify explicit-key versus competing ADC identity and deliberate
  ADC mode, valid bearer auth, configured native path, SDK model resolution,
  body version, no model field or default query, and corresponding unary/SSE
  stream selection. Verify cold/warm auth and cancellation during refresh
  and through inference/streaming, with no new model send after cancellation.
- [x] Exercise alias discovery and invocation with the pinned TS Gateway and
  Go Grafana clients. Assert route/candidate facts but no account configuration;
  exercise authorized and denied Cloud/self-hosted calls and confirm BYOK
  and saved catalogs cannot use the operator Vertex account.
- [x] Verify Messages and Chat settings at the native Vertex boundary, with
  function tool use and existing response/usage mappings. Use the existing
  adapter harnesses; do not duplicate the full non-Vertex matrices.
- [x] Verify mixed-provider fallback with Vertex as primary and fallback,
  no SDK retries, no additional attempt after commitment/effects, physical
  attribution and credential-safe token-exchange failure capture without
  changing ordinary native inference responses.

## 4. Document and validate

- [x] Document operator setup, authentication and feature/evidence limits.
  Update the Gateway architecture and glossary where affected. Record the
  provider gaps under the owning spec/registered parity policy.
- [x] Validate OpenSpec; run Gateway candidate-source and race tests, affected
  ProviderWire/command/Chat-adapter checks and `mise run parity-check`.
  Evidence is synthetic. The short race suite and launched-plugin command
  tests passed; four non-short local plugin-handshake failures reproduced
  on the SDK parent. No live-provider acceptance is claimed.
