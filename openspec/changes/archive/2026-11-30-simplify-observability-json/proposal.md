## Why

The Agent Observability mapper and hook reconstruction use the same recursive duplicate-rejecting walker for ordinary tool JSON and for checking whether signed reasoning can be safely reattached. These jobs need different rules. Inline Gateway JWKS already uses ordinary decoding after migration to the plugin host.

## What Changes

- Use the standard decoder for recording, hook requests and comparisons without rounding numbers. Leave hook response JSON syntax to the client’s normalization.
- Keep signed reasoning reconstruction strict with a separate one-member check.
- Add regression tests for current JWKS decoding and verification-key selection and for the existing raw output ambiguity and credential boundary. Neither Gateway path changes at runtime.
- Inventory nearby JSON helpers by caller and contract.

## Capabilities

### Modified Capabilities

- `agent-observability-middleware`: define JSON normalization and comparison without relaxing the signed-reasoning guard.

## Impact

The only runtime change is in the Go Agent Observability extension. Recording and hooks use ordinary JSON semantics for tool payloads without promising specific duplicate-member or casing behavior beyond what the decoder provides. Matched originals remain unchanged. There is no provider wire, auth, credential projection, API, dependency or toolchain change.
