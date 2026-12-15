## Why

A Cloud Gateway cannot issue coding-agent keys when its deployment uses an in-cluster HTTP proxy for Grafana.com. The issuer is disabled at startup without a diagnostic.

## What Changes

- Accept an HTTP or HTTPS Grafana.com API root supplied by the deployment. Keep the discovered stack URL HTTPS-only.
- Log one reason-only startup warning when Cloud issuer configuration prevents initialization.

## Capabilities

### Modified Capabilities

- `gateway-coding-agent-keys`: Specify the two endpoint policies and the startup diagnostic.

## Impact

Cloud key issuer setup and operator guidance. No changes to self-hosted issuance or the key management API.
