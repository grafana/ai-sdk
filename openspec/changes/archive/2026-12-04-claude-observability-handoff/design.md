# Design

## Context

A developer gets the catalog-backed Claude Code instructions in Grafana. Agent Observability can add tool execution and timing that Gateway inference alone cannot observe. It already owns the browser setup and Claude integration.

The registered Vercel baseline is `ai@7.0.184` (commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`). This Grafana UI handoff has no matching upstream SDK surface and does not change provider requests, SDK behavior or frontend streaming protocol.

## Decisions

- Put a single collapsed capture option after the manual instructions on the eligible Check screen, not in a fourth step and not behind a success acknowledgment. Preserve the signed-in catalog Messages gate. The existing-capture launch uses the same validated catalog URL and optional override; without an override it leaves the client's model settings intact. The browser never receives the local bearer.
- Use the Grafana app subpath and Agent Observability's [documented setup route](https://grafana.com/docs/grafana-cloud/observe-and-act/agent-observability/get-started/instrument-coding-agents/#configure-credentials). Open it only on user action in a new tab with no referrer; reconstructing a link from the catalog URL or probing the app would add coupling and could disclose data.
- Keep Skip as local view state and Already configured as an explicit choice, not detection. The stock command's temporary subshell does not configure future commands. Reuse the same guarded shell generator for an existing trusted, enabled user-scope capture plugin, with `claude --setting-sources user` instead of `claude --safe-mode`. The [Claude Code v2.1.326 changelog](https://github.com/anthropics/claude-code/blob/v2.1.326/CHANGELOG.md) names `--setting-sources user`; the [configuration guide](https://code.claude.com/docs/en/debug-your-config#test-against-a-clean-configuration) documents its scope. This establishes flag availability by that release, not a minimum or a tested pairing.
- Use the installed Claude hook, not `agento11y claude`: the [launcher](https://github.com/grafana/agento11y/blob/main/plugins/agento11y/internal/agents/claudecode/launch.go) can install or update host plugins, and the [integration docs](https://github.com/grafana/agento11y/tree/main/plugins/agento11y#opt-in-automatic-tags) describe installed hooks on direct host launches. The command does not manage Agent Observability credentials or override capture preferences. Link to its setup and Claude's plugin controls rather than duplicating those procedures.

## Risks / Trade-offs

- The stack may not have Agent Observability or the developer may lack access. The app does not check; the direct instructions stay open and independent.
- A metadata-only recommendation does not override existing capture or guard policy. Agent Observability owns those settings and exports.
- The capture variant is not safe mode. It requires a trusted directory and trusted Claude user and managed settings and hooks; a hook can read the environment at startup, and settings can override the catalog configuration. Checking `/status` before prompting can confirm the expected connection settings, but cannot make an untrusted profile safe.
- Synthetic shell tests check launch arguments, inherited model/capture settings, and missing-credential behavior. Mounted scenarios cover the catalog-only wizard, copied command parity with an explicit override, and unavailable setup returning to the direct path. These tests cannot establish paired CLI compatibility, session delivery, or combined usage. Label the handoff Preview and keep real-session readback separate.
