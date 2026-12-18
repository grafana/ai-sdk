## Why

Grafana Cloud may store a role UID that differs from the one the Gateway derives from its name. Writing that derived UID can fail even when the required role exists. This change addresses phase 7e of the Connect coding agents goal and relates to #1117.

## What changes

- Resolve missing role assignments by exact role name against the issuing Grafana instance.
- Grant the self-hosted issuer permission to list roles. Keep key access, token rotation and error responses unchanged.

## Capabilities

- Modified: `gateway-coding-agent-keys`.
