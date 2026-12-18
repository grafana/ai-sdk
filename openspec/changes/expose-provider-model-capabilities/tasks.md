# Tasks

## 1. Pinned export and parity evidence

- [ ] 1.1 Add a canonical export from the pinned npm public lookups using the exact source inventory for OpenAI aliases. Test scope, deterministic output, failure on pin or inventory mismatch, and unlisted-ID probes.
- [ ] 1.2 Add the differential conformance test for every exported row through the public Go lookups. Confirm the witness cases capture Messages vs. Responses/Chat, image aliases, multi-operation models, absence, explicit unknown and conditional support.

## 2. Go catalog API

- [ ] 2.1 Add the shared provider result, operation and endpoint types, support states, and typed operation values with godoc. Test omission vs. explicit false or unknown and preserve condition text.
- [ ] 2.2 Add strict generation of Go tables and both provider lookups. Verify exact IDs, complete endpoint and option metadata, and mutation isolation, and run the differential conformance test against the fresh export.
- [ ] 2.3 Document the advisory boundary alongside the existing capability spec and provider godoc. Run both provider module tests to verify request policy and advisory ID lists did not change.

## 3. Pin maintenance and integration

- [ ] 3.1 Wire freshness and differential checks into the parity task and hosted CI, document regeneration in the upgrade guidance, and add the evidence location to `test/conformance/PARITY.md`. Verify check mode rejects a stale generated table.
- [ ] 3.2 Run `mise run parity-check` against the registered pin. Verify that no request or SSE expectations needed to be regenerated.
