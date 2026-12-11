## Context

#858 added the Responses codec (`ai-gateway/openai/responses`), which maps a request to a provider call and provider stream parts to Responses JSON and SSE. It has a handler and an exported `WriteError`, and nothing mounts it. The Chat Completions and Anthropic Messages adapters are mounted through one route table in `ai-gateway/pkg/internal/gateway/routes.go`. Each entry declares a method, a path, a telemetry label, a handler, a host-error writer, whether it is a catalog route, and an inbound protocol label. The table must equal the routes in the committed manifest, which is generated from `ai-gateway/kinds/manifest.cue`.

The route is the second slice of #554. It follows #858 and precedes the Codex client run (#1049) and the SDK replay of the mounted route (#1048).

## Goals / Non-Goals

**Goals**
- Serve the codec on the namespace route and on the catalog route, with the same host composition as Chat Completions.
- Keep the route table, the manifest and the generated files equal.
- Show the route works with the official OpenAI clients through the test host, with a fake provider.

**Non-Goals**
- Codex compatibility, `web_search`, `apply_patch`, reasoning replay across providers, model slugs, a context length category, and the Connect coding agent page.
- Solving the 60 second route limit (#460) or Codex's resend behaviour.
- Any change to the codec's request or event mapping.

## Decisions

**Both routes.** The issue names `namespaces/{namespace}/v1/responses`, and #1123 needs the catalog route. Chat Completions has both, so this change declares both. If only the namespace route is wanted, the catalog route, its subresource and eight of the tasks drop out. This is an assumption to confirm.

**Same composition as Chat.** `productionRoutes` gains a Responses handler. A `responsesPath` wrapper rewrites the request path to the codec's `Path`, as `chatCompletionsPath` does. The catalog entry uses `clientagent.Middleware` with a new `clientagent.Responses` protocol label, so telemetry and agent hints work as for the other routes.

**Host error writer.** The codec package gets `NewHostErrorWriter`, shaped like Chat's, so the host can write permission, internal, BYOK discovery and catalog configuration failures in the Responses envelope. Permission maps to `403`, BYOK discovery to `400`, internal to `500`. Catalog configuration maps to `424`, the status the runtime's catalog configuration category uses. Chat's writer currently writes `500` for that category. That difference is unexplained; the first task checks whether it is intended before this change copies either behaviour.

**Manifest.** `kinds/manifest.cue` gains two paths, `createResponse` and `createModelCatalogResponse`, the latter with `x-grafana-declared-authz-subresource: "responses"`, and a `ModelCatalog/responses` get permission in the role definitions beside `ModelCatalog/chat-completions`. `mise run generate-ai-gateway-kinds` regenerates `aigateway_manifest.go` and `src/app-sdk-manifest.json`. The route table test that compares the table to the manifest then covers the new routes.

**Deadline and cancellation.** The codec ends a stream without a terminal event when the context ends. This change keeps that and documents it. Codex `rust-v0.164.0` retries any `response.failed` whose code is not one of a few terminal codes, and treats a stream that closes early as a retryable error, so a terminal event would not stop a resend. `response.incomplete` with reason `interrupted` is read by Codex as a normal completion with `end_turn: false`. That might let the client continue without replaying the request, but it is a reading of the source and has not been run, so it is left to #1049.

**No Gateway body bound.** The host spec already says the platform's route message size is the only bound. The Responses route follows it.

**Callers of `productionRoutes`.** The function takes one handler per route today, and several tests call it with `http.NotFoundHandler()` placeholders. Adding a parameter changes those callers; they are updated in the same change.

## Risks / Trade-offs

- A long Codex turn hits the 60 second route limit (#460) and Codex then resends it, up to its retry budget (default 5). The guide says so. Real turns stay unproven until #1049.
- The access role definitions gain a subresource. A deployment that pins role definitions needs the new `ModelCatalog/responses` permission before the catalog route can be used. The route test host covers the manifest side, not a live Grafana role grant.
- The route count in two specs and the architecture docs changes. A missed place leaves an inconsistent description, so the docs are tasks, not afterthoughts.

## Resolved Questions

1. **Both routes.** Mount both. #1116 and #1123 assume the catalog route for Codex, and the Chat and Messages specs mount both pairs. #554 lists only the namespace route, so the issue text lags. No document deprecates the namespace route.
2. **Catalog configuration status.** The Responses writer returns `424` `failed_dependency`, matching ProviderWire, the runtime category in all three adapters, the Chat spec and the docs. Chat's and Messages' host writers return `500` for this category because they predate it (added for ProviderWire in #775). No route can raise it today, so the `500` is a latent gap, not a decision. Fixing Chat and Messages is a separate change and is out of scope here.
3. **Rollout.** Add `ModelCatalog/responses` to `aigateway:modelinvoker` in the same change, as #886 and #825 did. Those changes recorded no migration step. Whether Grafana re-syncs fixed roles on plugin upgrade is decided in Grafana core and not recorded in this repo, so the release note says an Editor gets `403` on the catalog route until the manifest roles are synced.
