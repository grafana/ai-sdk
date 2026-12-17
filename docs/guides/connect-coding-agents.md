# Connect a coding agent to Grafana AI Gateway

**Preview:** The setup page supports Claude Code, OpenCode, Pi, and Codex.
Verify the connection from your agent; the page doesn't test it.

## Choose a catalog and get a key

1. In Grafana, open **AI Gateway → Connect coding agent** and choose your agent.
2. Choose a model catalog. Your agent uses that catalog's models and provider
   keys. If you cannot invoke catalogs, ask a Grafana administrator for the
   **Editor** basic role or, where available, the **Model invoker** role.
3. Select **Create key** and copy the token or the configuration that includes
   it. Grafana shows the token only when it is issued. You have one key, and it
   works with every catalog you can invoke. Reopen the page to replace it.
   **Replace key** immediately stops the old key from working. If replacement
   fails, you may be left without a key; try again and update any agent using
   the old token.

If you already have a Grafana service account token from this stack, select
**Use an existing token** and paste it into **Service account token**. Where
key management isn't available, the page shows **Add a service account token**
instead. Paste your token there. The page doesn't store a pasted token.

## Choose who records usage

On a Grafana Cloud stack with Agent Observability enabled, **Configure**
defaults to **Gateway records**. The Gateway records usage without a local
install. If you already installed agento11y capture for this agent, disable it
before starting the agent. Running the stock agent does not disable capture.

Choose **agento11y CLI** if you want the local CLI to record instead. This
option appears only for supported agents and catalogs that allow client
recording. The setup page keeps the same model route, models, and Gateway key.

1. Copy the updated configuration for your agent.
2. If the CLI isn't already connected to this stack:
   1. [Install the agento11y CLI](https://github.com/grafana/agento11y/tree/main/plugins/agento11y#install)
      if needed, then run `agento11y login` and choose **Grafana Cloud**.
   2. When login asks for your connection details, open **Agent Observability
      setup** from the Gateway page. Create the separate `sigil:write` token
      there and paste the connection block into your terminal, not into AI Gateway.
3. Start the agent with `agento11y claude`, `agento11y opencode`, `agento11y pi`,
   or `agento11y codex` instead of the stock command below. Use the launcher for
   OpenCode 2 so an existing background server doesn't keep old settings. On
   first setup in Codex, open `/hooks` and trust the agento11y hooks.

For managed setup, see the [noninteractive agent installers](https://github.com/grafana/agento11y/tree/main/plugins/agento11y#noninteractive-agent-setup).

Change modes between runs: stop the agent, replace the previous config, then
start it again. For Claude Code, keep any unrelated custom headers and replace
the old capture header rather than adding a second one. Remove the old capture
header if you switch to a configuration without a mode.

If a catalog administrator makes Gateway recording mandatory, an older CLI
configuration no longer opts the calls out of Gateway recording. Copy the
Gateway configuration again and disable installed capture to avoid duplicate
usage.

Self-hosted Grafana shows inference-only setup, without a tracking choice.
Cloud does the same if the page can't confirm that Agent Observability is enabled.

## Get a service account token

Create a service account in the same Grafana stack, or ask a Grafana
administrator for a token. The account needs permission to invoke model catalogs:

- **Grafana OSS and Enterprise without an active license:** Use the **Editor**
  basic role. The Gateway binds **Model invoker** to Editor, and these
  deployments can't assign it separately.
- **Licensed Grafana Enterprise and Grafana Cloud:** **Editor** also works.
  For narrower access, use basic role **None** and grant **Model invoker** and
  **Coding agent access**, which grants access to the AI Gateway app only.

[Add a token to the service account](https://grafana.com/docs/grafana/latest/administration/service-accounts/#add-a-token-to-a-service-account-in-grafana)
and paste it into the setup page.

## Configure and start Claude Code

Choose one of the page's configuration tabs:

- **Environment variables:** Add the exports to your shell profile, for example
  `~/.zshrc` or `~/.bashrc`, and open a new terminal. To undo, remove the exports
  from the profile and open a new terminal.
- **Settings file:** Merge the variables into `env` in `~/.claude/settings.json`,
  keeping any other settings. To undo, remove the copied entries from `env`.

Never put your token in a project's `.claude/settings.json` or commit it. Keep
`ANTHROPIC_API_KEY` empty so Claude Code uses `ANTHROPIC_AUTH_TOKEN` as the bearer
credential. The catalog base URL has no trailing slash, and the configuration
opts in to Gateway model discovery.

In a new terminal, run `claude`. In Claude Code, run `/status` and check that the
Anthropic base URL is your catalog URL. Run `/model` to choose a model from your
catalog, then send a prompt.

- **401:** Check that you copied the complete token, that it has not been
  revoked, and that `ANTHROPIC_API_KEY` is empty.
- **403:** Check that the token belongs to this Grafana stack and that the
  service account can access the Gateway and invoke catalogs. Remove any
  configured `apiKeyHelper`: Grafana rejects the `x-api-key` header it adds.
- **Unknown model:** Pick a model with `/model`. The picker shows only catalog
  IDs containing `claude` or `anthropic`. If the model isn't listed or a
  background model fails, see [manual model selection](anthropic-messages.md#claude-code).

## Configure and start OpenCode

Use OpenCode 2 (verified with 2.5.1).

1. Add the page's token export to your personal shell profile, for example
   `~/.zshrc` or `~/.bashrc`, and open a new terminal. Never commit the export.
2. Merge the copied provider into `~/.config/opencode/opencode.json`. Replace
   the `grafana-ai-gateway` provider block when changing catalogs, and keep
   your other settings. A project-root `opencode.json` or `opencode.jsonc` works
   too and takes precedence over global settings. Keep the literal
   `{env:GRAFANA_AI_GATEWAY_TOKEN}` reference in the JSON, not the token.
3. Run `opencode`, then choose a Grafana AI Gateway model with `/models`.

The configuration is a snapshot of the catalog's model listing, including
discovered models when available. OpenCode doesn't refresh the list for this
custom provider.
If the catalog changes, reopen the setup page and copy its configuration again.
To undo the setup, remove the provider block and, if no other agent uses it,
remove the export from your shell profile.

### Add a served model ID manually

If the page lists no models, ask an administrator for a served model ID (for example,
`anthropic/claude-sonnet-5`, where `anthropic` is the catalog's provider name).
Copy the catalog URL from **AI Gateway → Overview** and append `/v1`. Export
your Gateway token as `GRAFANA_AI_GATEWAY_TOKEN` in your personal shell profile
and add this provider to your OpenCode config:

```json
{
  "providers": {
    "grafana-ai-gateway": {
      "name": "Grafana AI Gateway",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": {
        "baseURL": "https://grafana.example/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/team/v1",
        "apiKey": "{env:GRAFANA_AI_GATEWAY_TOKEN}"
      },
      "models": {
        "anthropic/claude-sonnet-5": { "name": "Claude Sonnet" }
      }
    }
  }
}
```

Use the same method to add a known alias to a copied configuration. If you
don't know a served ID, ask the catalog owner to add a configured model.

## Configure and start Pi

These instructions use Pi 1.8.0.

1. Set `GRAFANA_AI_GATEWAY_TOKEN` in the shell that starts Pi, or add the
   page's export to your personal shell profile and open a new terminal.
   OpenCode uses the same export. Never commit the token or its export.
2. Merge the copied `grafana-ai-gateway` provider into `~/.pi/agent/models.json`.
   Keep the literal `$GRAFANA_AI_GATEWAY_TOKEN` in the JSON. When changing
   catalogs, replace just that provider block.
3. Run `pi` and use `/model` to choose a Grafana AI Gateway model.

Pi uses Chat Completions. The configuration is a snapshot of the catalog's model
listing, including discovered models when available. Pi doesn't refresh the list
for this custom provider. If the catalog changes, reopen the setup page and copy
the configuration again. To undo the setup, remove the provider and, if no other
agent uses it, remove the export.

### Add a served model ID manually in Pi

If the page lists no models, ask the catalog owner for a served model ID.
Copy the catalog URL from **AI Gateway → Overview** and append `/v1`. Use the
page's token export and add this provider to your `models.json`:

```json
{
  "providers": {
    "grafana-ai-gateway": {
      "baseUrl": "https://grafana.example/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/team/v1",
      "api": "openai-completions",
      "apiKey": "$GRAFANA_AI_GATEWAY_TOKEN",
      "models": [{ "id": "anthropic/claude-sonnet-5" }]
    }
  }
}
```

If you already have the generated Pi configuration, add the served ID or a
known alias to its `models` array instead.

## Configure and start Codex

Use [Codex 0.164.0](https://github.com/openai/codex/releases/tag/rust-v0.164.0)
with a Gateway that supports Codex on the Responses API. See the
[catalog Responses deployment limits](openai-responses.md#access).

1. Set `GRAFANA_AI_GATEWAY_TOKEN` in the shell that starts Codex. Use the same
   export as OpenCode and Pi. Never commit the export or put the token in TOML.
2. Choose a **Default model**. The page lists models served by the catalog
   and preselects the first one. In `~/.codex/config.toml`, set `model` and
   `model_provider` at the top level, before the first table. Add or replace
   just the `grafana-ai-gateway` provider, including its header table if present.
3. Run `codex` (or `agento11y codex` in CLI recording mode). For a different
   model, change `model` or run `codex -m <served-id>`. Codex's `/model` menu
   doesn't discover models from this custom provider.

Pick a served ID or alias that doesn't match Codex's bundled model names.
A namespaced ID such as `anthropic/claude-haiku-4-5` can use Codex's default
metadata and edit through its shell tool. If Codex recognizes the model name
(even after a namespace prefix), it can send an unsupported `apply_patch`
or Responses Lite request. Try a different served ID or ask the catalog owner
for an alias. The Gateway doesn't run Codex's hosted web search tool.

To undo setup, restore your previous top-level model settings, remove the
provider, and remove the export if no other agent uses it.

### Add a served model ID manually in Codex

If the page lists no models, ask the catalog owner for a served model ID.
Copy the catalog URL from **AI Gateway → Overview** and append `/v1`.
Set the token export and use this inference-only example:

```toml
model = "anthropic/claude-haiku-4-5"
model_provider = "grafana-ai-gateway"

[model_providers.grafana-ai-gateway]
name = "Grafana AI Gateway"
base_url = "https://grafana.example/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/team/v1"
env_key = "GRAFANA_AI_GATEWAY_TOKEN"
wire_api = "responses"
```

## Check or revoke your key

Where key management is available, **Your key** shows when the Gateway-issued
key was created and last used. It
cannot show the token again or tell you whether the agent is connected. Select
**Revoke** and confirm to stop all agents using that key. Tokens supplied through
**Use an existing token** or the token-only setup are managed on their own
service account in Grafana.

---

← [Authenticate to Grafana AI Gateway](gateway-authentication.md) · [Docs index](../README.md) · [Use Anthropic clients →](anthropic-messages.md)
