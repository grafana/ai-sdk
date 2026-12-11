## Context

The local Gateway already runs as a plugin in Grafana, using pinned OSS images and settings shared with the browser tests.

## Decisions

- Layer the Enterprise image pin and settings over the existing Compose service. Keep the provisioning, plugin build, router flags, and ports unchanged.
- Give OSS and Enterprise separate mise startup tasks that use the same plugin build.
- Require the Enterprise license in the developer's environment and read the exact root URL from the JWT subject. Grafana verifies the license.
- The registered Vercel Gateway client has no corresponding Grafana host configuration. No SDK API, protocol, or provider behavior changes.
