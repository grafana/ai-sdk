## Context

The Gateway already exposes a user-scoped key API and catalog-scoped Anthropic Messages and model discovery. The pinned Vercel Gateway client (`@ai-sdk/gateway` 4.0.163) consumes a configured bearer credential but has no equivalent Grafana onboarding flow. This page is Gateway-specific and does not change the upstream wire or conformance surface.

## Goals / Non-Goals

Guide a catalog invoker from Grafana to a local Claude Code setup and let them manage their own key. Do not add inference probes, key expiry, per-agent or per-catalog keys, or configuration for other agents.

## Decisions

- Keep the navigation entry available to all app users. Render an explanation without making requests when the signed-in user lacks catalog invoke access. Treat an actual key API 403 as authoritative even if browser permissions looked sufficient. Explain the Editor and Model invoker access paths without inferring a license from the Grafana edition.
- Keep key management independent of which catalog the agent will use. Use the key API's metadata to label Create vs. Replace and to show created and last-used times. Warn before replacing and confirm before revoking. Refresh metadata after writes because POST returns no timestamps and a failed write can change key state. Keep replacement hidden while presenting a newly issued key, unless the user explicitly reloads key status.
- Keep secrets in component state only. Surface a returned key once; offer a masked input for an existing service account token. On a 501 unsupported response, show a token-only setup with no key management controls. Link to the required access and show the create-service-account shortcut only to users holding `serviceaccounts:create`. Wait for initial key status before rendering credential actions.
- Use the selected catalog's slashless URL, the token as bearer auth, an empty API key, and model discovery opt-in. Render either shell-profile exports or the user settings file's environment block. Copy the original text independently of visual wrapping. Start and verify in Claude Code, not the browser.

## Risks / Trade-offs

A user can replace or revoke their key from another page or device; metadata is a snapshot, not proof a pasted or issued credential works. A failed replacement may leave no key. Keep the page marked Preview until stock Claude Code is verified against configured Grafana environments.
