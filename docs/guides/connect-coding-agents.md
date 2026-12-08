# Connect a coding agent to Grafana AI Gateway

**Preview:** Claude Code is the only agent available in the setup page. OpenCode,
Pi, and Codex are coming soon. The setup does not test your connection; verify it
from Claude Code.

## Choose a catalog and get a key

1. In Grafana, open **AI Gateway → Connect coding agent** and choose **Claude Code**.
2. Choose a model catalog. Claude Code uses that catalog's models and provider
   keys. If you cannot invoke catalogs, ask a Grafana administrator for the
   **Model invoker** role.
3. Select **Create key** and copy the token or the configuration that includes
   it. Grafana shows the token only when it is issued. You have one key, and it
   works with every catalog you can invoke. **Replace key** immediately stops
   the old key from working. If replacement fails, you may be left without a
   key; try again and update any agent using the old token.

If you already have a Grafana service account token from this stack, select
**Use an existing token** and paste it into **Service account token**. If the
page says **Key creation isn't available here**, paste it directly into that
field. The service account needs access to the Gateway app and permission to
invoke catalogs. The page doesn't store a pasted token.

## Configure and start Claude Code

Choose one of the page's configuration tabs:

- **Environment variables:** Add the exports to your shell profile, for example
  `~/.zshrc` or `~/.bashrc`, and open a new terminal. To undo, remove the exports
  from the profile and open a new terminal.
- **Settings file:** Merge the variables into `env` in `~/.claude/settings.json`,
  keeping any other settings. To undo, remove those four entries from `env`.

Never put your token in a project's `.claude/settings.json` or commit it. Keep
`ANTHROPIC_API_KEY` empty so Claude Code uses `ANTHROPIC_AUTH_TOKEN` as the bearer
credential. The catalog base URL has no trailing slash, and the configuration
opts in to Gateway model discovery.

In a new terminal, run `claude`. In Claude Code, run `/status` and check that the
Anthropic base URL is your catalog URL. Then send a prompt.

- **401:** Check that you copied the complete token, that it has not been
  revoked, and that `ANTHROPIC_API_KEY` is empty.
- **403:** Check that the token belongs to this Grafana stack and that the
  service account can access the Gateway and invoke catalogs. Remove any
  configured `apiKeyHelper`: Grafana rejects the `x-api-key` header it adds.
- **Unknown model:** Pick a model with `/model`. The picker shows only catalog
  IDs containing `claude` or `anthropic`. If the model isn't listed or a
  background model fails, see [manual model selection](anthropic-messages.md#claude-code).

## Check or revoke your key

**Your key** shows when the Gateway-issued key was created and last used. It
cannot show the token again or tell you whether the agent is connected. Select
**Revoke** and confirm to stop all agents using that key. Tokens supplied through
**Use an existing token** are managed on their own service account in Grafana.

---

← [Authenticate to Grafana AI Gateway](gateway-authentication.md) · [Docs index](../README.md) · [Use Anthropic clients →](anthropic-messages.md)
