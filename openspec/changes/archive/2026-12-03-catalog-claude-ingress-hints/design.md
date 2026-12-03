## Placement

Wrap the catalog Messages route's adapter inside the existing catalog parent validation and caller access check. Keep the typed client-reported value separate from the verified caller and operator observation; extraction runs once on ingress, not once per provider attempt. Other routes, the request body, and existing telemetry are untouched.

## Contract comparison

At registered Vercel AI SDK commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`, `LanguageModelV4CallOptions` has outbound HTTP headers and provider options but no coding-agent session field. The Grafana hint belongs to neither outbound channel. It is host-private, not a V4 wire deviation.

The app SDK v0.63.4 can carry HTTP header values over its v3 route RPC. A mounted synthetic-host test can prove that path, not that a particular Grafana deployment forwards the header or that any specific Claude Code release emits it.
