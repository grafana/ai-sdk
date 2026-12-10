## Why

Coding agents need a static credential Grafana accepts at the stack's app router. Catalog invokers should be able to issue and replace a key without asking a stack administrator.

## What changes

- Add a namespaced API to view, rotate and revoke the caller's own coding-agent key.
- Issue a Grafana service account token from an account with no basic role and only the catalog-invoker and Gateway app-access roles.
- Use the host's managed service account in self-hosted Grafana and the stack's exchanged service credential in configured Cloud environments.

## Non-goals

Agent setup UI, per-catalog keys, key expiry, offboarding automation, and changing catalog invocation or model protocols.

## Capabilities

- New: `gateway-coding-agent-keys`
- Modified: `gateway-caller-access`

## Impact

Gateway API, plugin IAM declaration, deployment configuration for Cloud issuance, and administrator authentication guidance.
