## Context

A named catalog exposes `GET /config` and `POST /v1/messages` under the same
prefix. Grafana authorizes discovery and Messages separately. The Messages
request uses a Grafana bearer, not an Anthropic API key. The UI only holds the
catalog prefix and the selected public model name.

## Decisions

- Generate a Bash/Zsh subshell using documented Claude Code settings. Set the
  main and Haiku/background selectors to the same selected public ID or alias.
  Pass the prefix as-is; the client adds `/v1/messages`. Refuse known Claude
  selector shortcuts because the client may substitute another model name.
- Keep the terminal bearer in the user's credential workflow. Read its local
  environment variable only when launching, stop if it is absent, and clear
  conflicting client keys and provider selection variables in the subshell.
  Use safe mode for the first trusted terminal session and disable nonessential
  client traffic and client telemetry in this profile.
- Require a trusted HTTPS URL (except local loopback) and hold back Grafana
  style `stacks-<stack ID>` namespaces conservatively. That name does not
  identify the deployment or its secure-value support, and a successful
  discovery response is not a readiness or authorization probe. Keep the
  admin request available to ask about this capability.
- Keep the source-backed preview separate from the evidence required to call a
  profile Verified: a named, exact stock Claude Code version running the
  approved terminal-auth workflow against the intended saved catalog. A user
  checking one text reply is not proof of background behavior, a tool loop, or
  effective credential scope.

Claude Code references: [gateway connection](https://code.claude.com/docs/en/llm-gateway-connect),
[model configuration](https://code.claude.com/docs/en/model-config), and
[environment variables](https://code.claude.com/docs/en/env-vars).
