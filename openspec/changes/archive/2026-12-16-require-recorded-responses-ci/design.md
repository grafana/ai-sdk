## Context

#1246 supplies official pinned SDK execution, recorded native checks, refusal probes, and race-built Gateway platform hosting over loopback TLS. Its explicit Responses selector leaves the existing packaged ProviderWire and recorded inbound inventories unchanged.

## Decisions

- Add a sibling step after the direct conformance summary, guarded for the same candidate events as recorded inbound replay. The existing direct conformance job historically finishes earlier than Gateway conformance, leaving room for the new step without serializing behind packaged and inbound replay. Reuse the runner's installed dependencies and Go cache, not an existing binary: ordinary Chat, Messages, packaged Gateway, and codec route checks do not build the plugin with Responses-only test trust.
- Keep the expected IDs and native turn counts in a small committed manifest independent of runner discovery. Require exact equality among the manifest, runner selection, results, and per-row evidence. Reuse the replay runner and existing checks.
- Publish only a versioned allowlist projection bound to candidate SHA, workflow run and attempt. Show bounded stage diagnostics rather than uploading raw replay files. The gate fails closed on missing, failed, partial, or contradictory evidence and evidence publication failure. Execution cancellation flows through runner cleanup rather than skipping required validation on a completed run.

## Non-Goals

No additional hosted jobs, trial workflow, shared test-trust binary, new recording, or implementation of additional Responses features.
