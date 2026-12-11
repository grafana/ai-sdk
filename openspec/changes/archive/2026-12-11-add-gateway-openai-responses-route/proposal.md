## Why

Codex reaches a custom provider only through the OpenAI Responses API, and the Gateway has no Responses route. The codec in `ai-gateway/openai/responses` (#858) maps requests and streams, but nothing mounts it, so no client can reach it. This is the plugin route slice of #554. It follows the Chat Completions and Anthropic Messages adapters, which already sit on the shared runtime and host contract.

## What Changes

- Mount `POST namespaces/{namespace}/v1/responses` and `POST namespaces/{namespace}/modelcatalogs/{name}/v1/responses` on the Gateway route table, with the Responses codec as the handler and the existing access, catalog parent check and request telemetry.
- Add a Responses host-error writer so access, internal and catalog configuration failures use the Responses error document, with a `clientagent` protocol label for the route.
- Declare both routes in the app manifest (`kinds/manifest.cue`), regenerate the committed manifest and frontend manifest, and keep the route table equal to it. The manifest grows from eleven to thirteen routes.
- Add test host scenarios through `ai-gateway/test/platformhost` for the route, with the official `openai-go` and `openai` clients, access refusal, credential isolation, and the route deadline.
- Document the route, its limits and the Codex deadline behaviour. The 60 second plugin route limit (#460) and Codex's retry of nearly every failure code are recorded as known limits, not solved here.
- Not in scope: `web_search`, `apply_patch`, reasoning replay across providers, model slugs, a context length category, the Codex client run (#1049), and Connect coding agent (#1123).

## Capabilities

### New Capabilities
- `gateway-openai-responses-route`: the namespaced and catalog Responses routes, their host composition, host errors, credential isolation, streaming and deadline behaviour, and test host evidence.

### Modified Capabilities
- `gateway-plugin-host`: the app manifest and the production route table gain the two Responses routes, so the route counts and the lists of declared routes change.

## Impact

- `ai-gateway/pkg/internal/gateway` (route table, wiring in `gateway.go`), `ai-gateway/openai/responses` (host error writer), `ai-gateway/pkg/internal/clientagent` (protocol constant).
- `ai-gateway/kinds/manifest.cue` and the generated `aigateway_manifest.go` and `src/app-sdk-manifest.json`.
- `ai-gateway/test/platformhost` and Gateway route tests; `docs/concepts/gateway-architecture.md`, `docs/concepts/gateway-glossary.md`, a Responses guide next to `docs/guides/openai-chat-completions.md`, and the Gateway README.
- Depends on PR #859 (the codec). This change builds on that branch and must land after it.
