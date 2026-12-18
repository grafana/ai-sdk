## Context

The Connect page already lists stored model catalogs and keeps one credential in component state. OpenCode 2.5.1 requires explicit models for a custom provider; the catalog's `/v1/models` serves the Anthropic listing format, not OpenAI discovery.

## Goals / Non-Goals

Provide directly usable OpenCode configuration for a stored catalog without putting the token in the JSON. Do not change key management, add discovery calls, or change Gateway protocol behavior.

## Decisions

Use OpenCode's native `@opencode/ai/providers/openai-compatible` package at the selected catalog URL plus `/v1`. OpenCode resolves `{env:GRAFANA_AI_GATEWAY_TOKEN}` and sends it as a bearer. The separate shell export can be kept in a personal shell profile.

Pass the selected catalog's canonical model IDs and display names to the page from the existing catalog list. Use only the data the page already has: no aliases, assumed context windows, or provider credentials. OpenCode substitutes variables before parsing JSON, so escape substitution openers in catalog data and leave only the intended token reference active. Let the user choose the session model in OpenCode rather than setting a global default.

The registered Vercel baseline (`@ai-sdk/openai-compatible` 3.0.100 and `@ai-sdk/anthropic` 4.0.115) likewise uses bearer for an OpenAI-compatible API key and a separate auth token for Anthropic bearer. The setup is a Gateway extension and does not change its adapters or any provider wire behavior.

## Risks / Trade-offs

The list is a snapshot. Users can copy the config again when models change. For an empty list, provide manual setup guidance instead of copying an unusable config.
