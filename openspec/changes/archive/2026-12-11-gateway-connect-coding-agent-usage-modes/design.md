## Context

The page generates config from the selected catalog and the user's existing Gateway credential. Cloud recording has two independent producers: the Gateway's customer export and agento11y CLI capture. The catalog API exposes an optional `spec.allowClientObservabilityOptOut` (absent means true); the Gateway enforces it for `X-Grafana-Coding-Agent-Capture: cli`. The `gateway` marker is reserved for installed capture to recognize in a future release.

The registered Vercel Gateway reference is `@ai-sdk/gateway` 4.0.163, commit `768cd3ac`. Its language-model client combines request and observability headers at the HTTP boundary. This change is a Grafana setup-page extension for stock agents and has no equivalent upstream page; it does not change that SDK contract, provider payloads, or streaming.

## Goals / Non-Goals

**Goals:** Reuse the current key and catalog setup, offer one recording producer at a time, and preserve the inference-only clipboard output.

**Non-goals:** Read or store Sigil credentials, change runtime telemetry, attest to export health, or manage CLI installation.

## Decisions

- Use Grafana's Cloud stack namespace and the existing Agent Observability plugin-enabled signal. No hostname, region, or extra endpoint. Bound the initial lookup before generating a Cloud recipe. Fall back to inference-only if the app is unavailable or cannot be confirmed in time, without a late change on that visit. Do not poll or derive the mode from export health.
- Keep the selection in page state. Every agent or catalog change resets it to Gateway. Read the opt-out flag with a local optional accessor until the catalog client type exposes it. The supported CLI pairs are defined in the page; during Preview they are available for live verification before wider rollout.
- Configure Claude Code with `ANTHROPIC_CUSTOM_HEADERS`, OpenCode through the OpenAI-compatible provider's `settings.headers`, and Pi through provider `headers`. Add Pi's supported session-affinity compatibility options and fixed agent marker only for Gateway recording. Claude Code and OpenCode already send native session hints.
- Link to the same Grafana stack for CLI setup and use its launcher instructions. Recommendation to disable installed capture in Gateway mode remains until the CLI can recognize the Gateway marker reliably.

## Risks / Trade-offs

- Enabled app is not proof that the Gateway is exporting on that stack → validate live delivery before wider rollout; the page does not claim to have verified it.
- Older backends can ignore the capture marker and allow duplicate recording → deploy the backend contract for catalog opt-out, capture markers and session hints before exposing this page on Cloud, even under Preview.
- Old CLI config can still record if a catalog owner disables opt-out → explain recopying the Gateway config and disabling installed capture. The Gateway enforces the current catalog policy.
- The user may retain old local settings or launch a process with stale environment → advise replacing the previous recipe and switching between runs.
