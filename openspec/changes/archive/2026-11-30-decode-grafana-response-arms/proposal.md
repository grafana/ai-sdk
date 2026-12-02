## Why

The independent Go Gateway client projects JSON through an exact-name field filter before typed decoding. It can also reject a supported warning, source or generated-file arm because an unrelated field has a different type. The client needs to accept representable responses without imposing a second copy of server output validation.

## What changes

- Decode the selected response arm with ordinary typed JSON decoding. Preserve required fields, presence, order and opaque data.
- Ignore error `param` for HTTP and committed stream error classification. Keep the public Grafana Go error categories, bounded messages, status and retryability.
- Verify the typed projection and its limits against the registered TypeScript Gateway client using synthetic local endpoints.

## Capabilities

### Modified capabilities

- `grafana-gateway-client`: normalize supported unary and streaming payloads and consume opaque error parameters.

## Impact

The Apache Grafana client, its conformance evidence, and its response documentation. No request codec, server schema, public API, framing, resource policy, dependencies or minimum Go changes.
