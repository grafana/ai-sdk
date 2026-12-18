## Why

When Grafana cannot manage a coding-agent key, the public error is intentionally generic. Operators currently cannot tell which step failed.

## What Changes

Emit one redacted warning for each failed key operation by a verified user. Keep successful audit events, permissions and HTTP responses unchanged.

## Capabilities

### Modified Capabilities

- `gateway-coding-agent-keys`: Require safe failure diagnostics for view, create and revoke.

## Impact

Gateway key management and pod logs only. No client or credential changes. Refs #1117.
