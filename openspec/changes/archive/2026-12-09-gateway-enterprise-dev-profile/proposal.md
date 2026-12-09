## Why

Gateway contributors need to exercise Grafana Enterprise-only functionality locally without changing the default Grafana OSS environment.

## What Changes

- Add an opt-in Grafana Enterprise environment for local Gateway development.
- Keep the default development environment and browser tests on Grafana OSS.

## Capabilities

### Modified Capabilities

- `gateway-plugin-host`: document the local Enterprise host alongside the unchanged OSS default.

## Impact

Local Docker Compose configuration, mise tasks, and Gateway contributor documentation only.
