## Context

The inbound lane uses a configured catalog and proves the backend receives its synthetic operator key. Its existing allowed differences are operator evidence, not a universal rule for data from customer-owned accounts.

## Decisions

- Add a Go and Node row for unary and streaming text in each recorded API. Route them through a real saved-catalog resource on the same platform host using a separate synthetic provider key and an allowlisted loopback endpoint. Verify which key reaches the replay backend.
- Keep intentional operator omissions directional. Compare customer-tier, fingerprint, usage geography/speed and served model against direct SDK replay; track current losses as exact failures. Preserve opaque diagnostics and random stream padding omissions in both modes.
- Pin only observed evidence for stop details. Current mounted recordings demonstrate missing versus null; they are not non-null refusal evidence. Keep existing provenance and the regular incremental delivery and raw Chat schema checks.
