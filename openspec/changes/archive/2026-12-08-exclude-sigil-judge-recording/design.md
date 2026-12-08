## Decision

Match the host-configured service identity against the verified direct actor before customer settings lookup. The same actor identifies both a service calling alone and a service acting for a user. Reserve that identity for judge work. Account selection, user authorization and operator recording remain independent.

## Upstream alignment

The pinned Vercel AI SDK 7.1.1 and Gateway 4.0.163 define client and model behavior. Grafana Cloud token delegation and stack telemetry eligibility belong to the plugin host. This change preserves the client request and provider response contracts.
