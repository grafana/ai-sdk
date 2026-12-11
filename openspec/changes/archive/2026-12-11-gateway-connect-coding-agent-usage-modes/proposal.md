## Why

Coding-agent users can route model calls through a Gateway catalog, but the setup page does not explain who records usage. On stacks with Agent Observability, users need a no-install default and a way to keep an existing agento11y workflow without recording the same call twice.

## What Changes

- Default to Gateway recording on Grafana Cloud when the Agent Observability app is enabled. Offer agento11y CLI recording for supported agents under Preview when the selected catalog allows client opt-out.
- Generate the capture marker and Gateway session configuration where needed, without changing the URL, models, or credential. Leave inference-only configuration unchanged.
- Explain how to set up the CLI on the same stack and avoid overlapping capture when switching between runs.

## Non-goals

No recording backend, app setting, new endpoint, credential changes, Sigil token entry, live delivery detection, or changes to installed capture behavior.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-connect-coding-agent`: Cloud-only usage tracking recipes, catalog control, and CLI handoff.

## Impact

Connect coding agent page, mounted frontend tests, and the setup guide. No Go runtime, provider payload, or SSE changes.
