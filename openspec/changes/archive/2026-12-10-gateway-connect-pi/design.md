## Context

Pi 1.8.0 configures compatible APIs under `providers` in `~/.pi/agent/models.json`. For a custom provider its model list is static; the Gateway's Anthropic-format `/v1/models` is not used by Pi.

## Goals / Non-Goals

Generate a native Pi configuration from the selected catalog and one shared Grafana key. Do not add a backend route, Pi extension, automatic discovery, or key-management behavior.

## Decisions

Use `openai-completions` with the catalog URL plus `/v1`. Pi reads `$GRAFANA_AI_GATEWAY_TOKEN` at request time and sends `Authorization: Bearer`. Its Anthropic API-key mode uses `x-api-key`; setting `authHeader` also sends a bearer but does not remove that header. The registered Vercel references, `@ai-sdk/openai-compatible` 3.0.100 and `@ai-sdk/anthropic` 4.0.115, use bearer for the former and distinguish API-key from bearer mode for the latter. No wire behavior changes.

Reuse the page's catalog model IDs and display names and the same token export as OpenCode. Pi uses its own defaults for unknown capabilities. Select a model in Pi instead of changing Pi's global defaults.

## Risks / Trade-offs

The list is a snapshot of configured models, not every served ID. Copy it again after catalog changes, or manually add a known alias or a served qualified ID. An empty list links to the manual setup instead of generating a placeholder model.
