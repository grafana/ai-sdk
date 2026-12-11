## Why

Claude Code can list a gateway's models in its `/model` picker. With `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1` and `ANTHROPIC_BASE_URL` set to a gateway, it calls `GET {base}/v1/models?limit=1000` at startup, expects Anthropic's List Models format, waits 3 seconds by default and treats any redirect as a failure. A stored catalog's base URL serves `POST v1/messages` but no models route, so Claude Code cannot show what the catalog serves and developers must type model aliases by hand.

## What Changes

- Serve `GET .../modelcatalogs/{name}/v1/models` in the format of Anthropic's List Models API. It returns the IDs the catalog serves, aliases included, with `limit`, `after_id` and `before_id` paging and the `first_id`, `last_id` and `has_more` fields.
- Declare the route in the manifest with the `get` check on `modelcatalogs/config`, the check catalog discovery already declares. `aigateway:modelinvoker` already grants it, so no role changes.
- List through the same stack-catalog lister that catalog `config` uses, so listed IDs, inventory admission, the 30-second inventory cache and the two-second and 1,024-ID discovery budgets are shared. The route starts no provider listing of its own, and a provider that never answers does not delay the Gateway's response past the two-second inventory bound.
- Answer the canonical path directly and never redirect it.
- Use fixed Anthropic error documents with `Cache-Control: no-store` for every outcome.
- Record the differences from Anthropic's API in the spec and in the Anthropic Messages guide, and update the architecture walkthrough, glossary and Gateway README.

## Non-goals

- An OpenAI-format `/v1/models` for Chat Completions clients. It is a possible follow-up.
- Serving the route on the namespace (operator catalog) routes.
- Filtering entries for Claude Code's `claude` or `anthropic` ID match. The client applies that rule.
- Capabilities, token limits, release dates or retirement schedules, which the Gateway does not hold.
- A Connect coding agent page or any other UI.
- Proof that stock Claude Code lists a catalog's models in `/model`. That is separate evidence work.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: the catalog model list route, its entries and its pagination.
- `gateway-configured-discovery`: the model list lists what catalog `config` lists, using the same admission and cache.
- `gateway-model-catalog-kind`: `aigateway:modelinvoker` covers the route through the `config` check.
- `gateway-plugin-host`: the manifest and route table gain one catalog route.

## Impact

One additive route, declared in `kinds/manifest.cue`, with the regenerated manifest and Go types. A new handler in `anthropic/messages` and one route-table entry. The stack-catalog lister built for discovery is shared with the new handler. No new role, grant, dependency, setting, provider request path or change to inference, discovery or admission.

**Not parity-sensitive.** The Vercel AI SDK has no counterpart for this route. See the design's parity boundary.
