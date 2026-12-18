# Tasks

## 1. Go SDK and dependency graphs

- [x] 1.1 Reconfirm the dependency target and current integration base before editing. Integrate the current target without rewriting history; verify the Gateway graph retains at least `x/net v0.64.0` and `x/crypto v0.60.0`.
- [x] 1.2 Adopt `openai-go/v4 v4.3.0` across the linked OpenAI, Mantle and Gateway call sites and replay consumers, including the tagged OpenAI replay import. Document the SDK-typed API changes in godoc and the OpenAI and Bedrock guides; compile representative constructors and raw SDK options in the OpenAI, Bedrock and Gateway module tests.
- [x] 1.3 Retain the Agent Observability v1.80.0 parity oracle and its unchanged scenarios; verify `mise run test-agent-observability-middleware` and `mise run test-agent-observability-conformance`. Keep native Anthropic's existing v2 selection. Restore transitive YAML expectations and tidy the affected modules; verify readonly graph resolution, `mise run test-module-policy` and `mise run verify-module-requirements` without workflow, manifest or release metadata changes.

## 2. Native OpenAI endpoint policy

- [x] 2.1 Require HTTPS at operator startup for `type: openai`. Prove a trusted HTTPS override and the native default work through the explicit shared client, and that HTTP, including loopback, fails before readiness or I/O with a field-only error. Retain the redirect, proxy, response limits, verified certificates and zero-SDK-retry checks; include an untrusted-certificate case and an unaffected HTTP provider control.
- [x] 2.2 Enforce the provider's scheme at stack-catalog admission and use and when decoding every BYOK account. Add focused tests for listed HTTPS success with account-specific credentials, listed HTTP/loopback refusal, previously saved HTTP, an unused HTTP BYOK account, redacted existing error categories and zero provider requests on refusal. Document the native OpenAI HTTPS migration in the existing Gateway endpoint/operator guidance; verify other provider rules and the generic list are unchanged.

## 3. Wire and transport evidence

- [x] 3.1 Migrate affected deterministic OpenAI generate, stream and replay endpoints to trusted TLS without credential-transport bypass, TLS verification bypass, production trust changes, or changes to recorded inputs. Run provider tests and tagged replay; compare unchanged request, output, SSE, usage, metadata, errors, header precedence and credential-redaction evidence. Treat changes in JSON omission, compaction, or response semantics as findings, not as new expected snapshots by default.
- [x] 3.2 Run offline Mantle and Azure Responses transport coverage. Prove Mantle bearer and SigV4 routing, per-attempt final-body signatures and retry behavior, redirect/override refusal, web-source suppression and continuation. Prove Azure/OpenAI namespace resolution, header precedence and stored item continuation. Keep ordinary Anthropic and OpenAI-compatible behavior outside the migration.
- [x] 3.3 Use trusted test TLS for the affected Gateway/ProviderWire, official-client and Go/TypeScript integration cases. Prove native OpenAI through the built plugin, including the listed HTTPS stack route, disallowed admission, BYOK through both registered clients and the unaffected operator plain-HTTP control. Preserve existing inbound protocols, assertions and clients' versioned wire contracts; leave unrelated fixtures unchanged.

## 4. Candidate and release verification

- [x] 4.1 Run `mise run parity-check`, `mise run test-integration`, `mise run test-conformance-gateway`, `mise run test-race`, and the candidate-source Gateway and plugin validation applicable to this work. Compare against the pinned reference and current-main results, and record any unavailable local lane rather than substituting unrelated CI.
- [x] 4.2 Capture the release compatibility impact and coordinated OpenAI/Bedrock/Gateway release plan. Verify source first-party requirements and release-intent handling, confirm the mixed v3-tag/v4-source graph is not a supported consumer combination, and prepare the offline Mantle constructor/continuation consumer scenario for the published dependency cohort. Do not edit generated release metadata or publish from this change.
- [x] 4.3 Review the exact candidate against the approved design, carried-forward security floors, accepted parity evidence and maintained Gateway architecture/glossary. Run the required review loop and record the base, head, focused tests, resolved findings and any unresolved proof gaps.

## Workflow follow-up

- Sync and archive the change after implementation and review; validate the archived artifacts. After authorized publication of the source candidate, verify all required hosted checks on the exact live head, including aggregate `ci`, module-resolution, parity-baseline, direct and Gateway conformance, integration, race, plugin validation, and release readiness. Report queue or infrastructure failures separately from source regressions.
- For a later authorized normal release, confirm the release candidate contains compatible OpenAI, Bedrock and Gateway module versions and publishes OpenAI before its dependents. On the actual tags, verify a fresh external consumer with `GOWORK=off`, no local replacements, and public proxy/checksum resolution; include the Mantle constructor/continuation scenario alongside existing release verification. Candidate-source success is not evidence that the published cohort resolves.
