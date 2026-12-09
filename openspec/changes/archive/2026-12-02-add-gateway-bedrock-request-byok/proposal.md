# Proposal

## Why

An authenticated Grafana Cloud caller can bring a request account to direct Anthropic or OpenAI, but cannot run Bedrock Converse with its own AWS account. Extend the existing ProviderWire BYOK path so the caller's AWS account, not the Gateway deployment, serves and pays for the request.

## What Changes

- Accept `bedrock/<model>` and ordered `providerOptions.gateway.byok.bedrock` accounts with `accessKeyId`, `secretAccessKey` and optional `region`. Use `us-east-1` as the Grafana default; sign only with the selected request pair and its resolved region. Explicitly reject submitted `sessionToken` for this request contract.
- Bind Bedrock request accounts to the regional AWS Runtime HTTPS endpoint. Treat an equivalent `baseURL` as unset; reject any override, even if listed. Existing providers keep their custom-endpoint rules.
- Reuse request routing, deadlines, fallback, usage and attempt reporting. Keep signing/auth diagnostics safe and raw BYOK out of Gateway capture. Configured accounts, ambient AWS identity and other tenants' accounts are never eligible.
- Add typed Go fields and prove unary and streaming with the exact-pinned TypeScript client and the independent Go client. No new BYOK ingress, discovery, catalog storage, workload credential path or auth refactor.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-request-byok`: supported destination, typed Bedrock account and request-owned execution.
- `gateway-provider-configuration`: retain the operator-only workload boundary when separately authorized Bedrock BYOK is available.
- `gateway-custom-endpoints`: native-only exception for Bedrock request accounts, without changing the list for other providers.
- `gateway-attempt-failure-evidence`: distinguish Bedrock's native-boundary protection from the shared configured-key-only summary pass.
- `grafana-gateway-client`: optional typed Bedrock account fields without changing valid direct-account JSON or raw option encoding.

## Impact

ProviderWire V4 Cloud BYOK selection, the Go Grafana client, Gateway docs and focused deterministic tests. Depends on an approved named base carrying the shared regional/SigV4-only Converse candidate, transport and evidence protections from the operator delivery. The operator implementation is not part of this change. Vertex BYOK is a neighboring change, not a prerequisite.
