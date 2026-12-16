## Why

#554 asks for Codex to work through the Gateway Responses route. A manual run of Codex `rust-v0.164.0` against the route from #1202 and Claude Haiku showed that the default Codex configuration fails with a fixed `400`, and that sessions only work after the operator turns off `web_search` and `multi_agent`. Codex sends the `web_search` hosted tool and the `namespace` tool (sub-agents and every MCP server) to every provider, so refusing them fails every default session. The same run settled which of the four open choices in #554 can be answered from evidence.

## What Changes

- Accept the hosted `web_search` tool. The Gateway does not forward it, records a warning, and ignores `web_search_call` input items.
- Accept `namespace` tools made of `function` tools. The Gateway sends the nested functions to the provider under unique flat names, returns each call as a `function_call` carrying the original `namespace` and `name`, and maps replayed calls back.
- Emit and accept the opaque reasoning envelope: a reasoning output item carries the provider's reasoning and signature in `encrypted_content`, and a replayed item is restored only for the same provider and model. A mismatch drops the item.
- Refuse the Responses Lite request shape (tools in an `additional_tools` input item) with a distinct fixed error document, so an operator can tell it from other refusals.
- Keep refusing the freeform `custom` tool and `custom_tool_call` items. Document that operators avoid `apply_patch` by choosing a gateway model name that does not match Codex's bundled catalog, or by pointing Codex at a `model_catalog_json` entry without `apply_patch`, so Codex edits through the shell.
- Document the Codex `config.toml` that works, the pinned release, the evidence and the limits, and add a Codex compatibility check that runs the pinned client against the plugin test host.

## Capabilities

### New Capabilities

- `gateway-codex-compatibility`: the supported Codex release and configuration, model name guidance, the Lite refusal, and the evidence the claim rests on.

### Modified Capabilities

- `gateway-openai-responses-codec`: hosted `web_search`, `namespace` tools, function call namespace mapping, the reasoning envelope, and the added fixed refusal document.

## Impact

- `ai-gateway/openai/responses`: request decoding, tool mapping, stream and unary output, error documents.
- `docs/guides/openai-responses.md` and a new Codex section or guide, `ai-gateway/README.md`, architecture and glossary pages.
- Tests: codec unit tests, host tests through the plugin test host, an official client check, and a pinned Codex run recorded as evidence.
- No manifest, route or role change.

## Non-Goals

- ChatGPT login pass-through, WebSockets, Responses Lite support, hosted OpenAI tools beyond accepting `web_search`, server-side response storage and the Codex model catalog endpoint, as listed in #554.
- Mapping the freeform `apply_patch` tool to a function tool. It can be added later if operators need catalog-matching model names.
- A terminal event when a deadline or cancellation ends a stream. That is tracked separately.
