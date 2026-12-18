## Context

Phase 7f of the Connect coding agents goal covers the page, not the catalog API
or live agent verification. The existing Gateway route is the model-list
contract; pinned Vercel AI SDK 7.1.5 and `@ai-sdk/anthropic` 4.0.120 do not own
the Grafana page or expose this listing in the Anthropic provider.

## Decisions

- Use the browser's Grafana session to request the selected catalog's
  `/v1/models`. Explicitly select Anthropic format with
  `anthropic-version: 2023-06-01`, matching the version header the pinned
  Anthropic provider uses.
- Keep the returned page order before native serialization. Pi preserves that
  order; OpenCode uses a JSON object, so integer-like keys retain JavaScript's
  existing enumeration order. Use only IDs and display names. Don't expose
  a result until all pages have loaded.
- Share the selected catalog's loaded snapshot between OpenCode and Pi.
  Ignore results for a catalog that is no longer selected. Claude Code
  continues discovering its own models.
