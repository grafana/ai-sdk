# Proposal

## Why

The App SDK upgrade moves plugin authentication into the Plugin SDK and requires a matching manifest generator. Taking the upgrade without adapting those boundaries would change idle health authentication and leave generated output unverifiable against the runtime.

## What Changes

- Migrate the Gateway to App SDK and App SDK logging v0.64.2, using the existing Plugin SDK v0.303.1 for the relocated host integration.
- Keep idle health probes healthy without credentials and continue refusing token-bearing calls when no verifier is configured. Preserve the verified v3 route and admission boundary, idle diagnostics, and Gateway-owned startup behavior.
- Match the manifest generator to the runtime using supported scaffold tooling, regenerate from the existing CUE source, and retain the committed-output drift check.
- Do not change public APIs, manifests' declared routes, access rules or resource schemas, provider wire behavior, security versions, or release policy.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-plugin-host`: Make the idle health authentication and Gateway-owned runner selection guarantees explicit across SDK upgrades.
- `gateway-plugin-packaging`: Require the checksummed manifest generator version to match the App SDK runtime and keep generated output validation.

## Impact

Gateway composition, plugin host tests and diagnostics, Gateway module dependencies, and the manifest generator and generated artifacts. No new deployment setting or caller-visible change is intended.
