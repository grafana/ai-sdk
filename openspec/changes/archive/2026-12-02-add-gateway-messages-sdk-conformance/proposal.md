## Why

Handler tests bypass platform authentication and do not run an official Node client.
Verify the supported Anthropic Messages subset against the mounted route with both
official clients and distinguish ignored or refused settings from implemented features.

## What Changes

- Add required Messages rows to the shared inbound inventory using pinned official
  SDKs, native Anthropic replay, and separately labeled synthetic scenarios.
- Check both SDK-visible outcomes and native requests or non-invocation.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: extend deterministic official-client evidence
  to the mounted route.

## Impact

Test tooling and evidence documentation only. No adapter behavior, policy, provider
baseline, Chat inventory, or deployed Grafana or Claude Code support change.
