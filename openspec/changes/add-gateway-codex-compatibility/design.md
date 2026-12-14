## Context

See proposal.md for the motivation. Observed behavior comes from a manual run of Codex `rust-v0.164.0` against the route from #1202 and a read of the Codex source at that tag.

- Codex sends `web_search` (`{"type":"web_search","external_web_access":false}` by default) and the `namespace` tool to every provider. `multi_agent_v1` and all MCP servers use the namespace shape, with nested `function` tools. A returned call is a `function_call` with an optional `namespace`, and Codex routes by the `(namespace, name)` pair, so a call without the namespace does not match.
- Codex clears `encrypted_content` on every item except `reasoning` and compaction items for a non-OpenAI provider, then replays reasoning items as stored. It keeps an item id only when it looks like `prefix_suffix`.
- `apply_patch` exists only as a freeform `custom` tool. It is sent when the matched model entry has `apply_patch_tool_type`. An unknown slug gets no tool and falls back to minimal metadata. Matching is by longest prefix of the bundled catalog. Ten of the eleven bundled entries use the Responses Lite shape, which moves tools into an `additional_tools` input item.
- The codec today refuses `web_search`, `namespace`, `custom` tools and `custom_tool_call` items, accepts and ignores `function_call.namespace`, and validates then drops `reasoning` items.

## Goals / Non-Goals

**Goals:** a default Codex session works with the pinned release on a model name that does not match Codex's catalog, including sub-agent and MCP tools, with reasoning preserved across turns for models that return it.

**Non-Goals:** see proposal.md. Mapping `apply_patch` and supporting Lite are not part of this change.

## Decisions

### web_search is accepted and dropped

The provider has no equivalent in the shared provider interface, and Codex does not check that the tool is honored. The codec accepts the tool, omits it from the provider call and records an unsupported feature warning through the existing warning path, with a counter. Operators who want Codex to stop sending it set `web_search = "disabled"`. Refusing it would fail every default session, and failing silently with no record would hide a requested capability.

Alternative: refuse and require `web_search = "disabled"`. Rejected because the first request of every default session fails with a fixed `400` that does not name the tool.

### Namespace tools are flattened with a deterministic name map

Each nested function becomes a provider tool named `<namespace>__<name>` when that fits the provider limit (64 characters, letters, digits, `_` and `-`). A longer or colliding name is shortened and gets a short hash of the pair, which keeps the name the same whenever the same tools are declared. The map is built per request from the declared tools, which Codex resends in full on every turn, so the Gateway keeps no state. On output, the call is returned with the original `namespace` and `name`. On replay, `(namespace, name)` is looked up in the same map. A top-level function whose name equals a flat name is renamed by the same hash rule on the namespaced side, never the top-level side.

Alternative: drop namespace tools. Rejected because MCP tools and sub-agents would disappear silently.

### Reasoning envelope in encrypted_content

The envelope is a prefixed, versioned JSON document, base64url encoded: version, provider type, served model, and the provider reasoning parts with their metadata (for Anthropic, the thinking text and signature, or redacted data). It is bounded in size and restored only on an exact provider type and model match, because signed thinking is valid only for the model that produced it. Any other case drops the item and counts the drop.

The envelope is validated, not authenticated. The provider checks its own signatures, and a caller can already put assistant text in a prompt, so a forged envelope grants nothing new. Authenticating it would need a gateway key and its rotation, which is not worth the cost here. The item id is minted as `rs_` plus a suffix so that Codex keeps it.

Provider check (task 1.1): the Anthropic stream carries thinking text in `reasoning-delta` parts and the signature in a separate `reasoning-delta` part whose provider metadata is `{"anthropic":{"signature":...}}`. A redacted block carries `{"anthropic":{"redactedData":...}}` on `reasoning-start`. A prompt reasoning part is converted back to a thinking or redacted block from its provider options in the same two shapes, so per-block text plus that metadata is enough for the envelope.

Live check (task 1.2): `claude-haiku-4-5` with `reasoning.effort: medium` returns a reasoning item with a summary, then a message and a function call. A tool continuation sent without the reasoning item also succeeded on this model. Replay is therefore not needed for correctness on every model, and the envelope is chosen for continuity of reasoning across turns and for models or settings that do require preserved thinking blocks. It was not proven here that any model fails without it.

Alternative: drop reasoning on replay. Not chosen, to keep prior reasoning available to the model, with the caveat above.

### Lite and apply_patch are documented and refused

An `additional_tools` input item means the client is in the Lite shape. A distinct fixed refusal, `unsupported_client_mode`, tells the operator why, because the generic `400` cost most of the debugging time in the manual run. The freeform `apply_patch` tool stays refused. The guide tells operators to choose a model name that does not match the bundled catalog, which also keeps Lite and `apply_patch` off.

## Risks / Trade-offs

- Dropping `web_search` means a Codex user gets no search. This is a documented limit.
- The reasoning envelope depends on the provider and model returning thinking. Anthropic Haiku returned none in the manual run, so reasoning replay needs a run with a model that does. If the provider layer does not expose the signature through provider metadata, the envelope cannot be built and this decision needs revisiting.
- Namespace flattening can produce names that look odd to the model. Sub-agent quality is not measured here.
- The documented Codex behavior is read from one tag. A later release can change any of it, which is why the claim names the release.

## Open Questions

None that change what gets built. Provider metadata for signatures is checked in the first task, before any envelope code.

## Recorded Codex run

Pinned release `rust-v0.164.0` (official binary), default tool set (`web_search` and the `multi_agent_v1` namespace sent), unknown model name `codex-live`, plugin test host in self-hosted topology, real Anthropic provider. Run date 2026-12-11, repeatable with `mise run test-codex-responses`.

- Shell turn on `claude-haiku-4-5` and `claude-opus-4-5`: two requests, `exec_command` call, continuation, file contents correct.
- Thinking on `claude-opus-4-5` (effort `high`): the second request replayed a `reasoning` item whose `encrypted_content` started with the envelope prefix, and the provider accepted it.
- Sub-agent on `claude-opus-4-5`: `spawn_agent` and `wait` through `multi_agent_v1` completed, five requests across parent and child sessions, namespaced `function_call` items replayed.
- Not run: `apply_patch` (refused by design on a catalog-matching slug), Responses Lite models, OpenAI, Bedrock and OpenAI-compatible targets, compaction, `web_search` with a provider that could search. `claude-sonnet-4-5` was retired on 2026-11-30 and returned 404, so it was not used.
- Forged reasoning value that names the serving provider and model: it reaches the provider, which rejects the signature, and the caller gets a 424 `failed_dependency`. The Gateway cannot validate signatures, so this is documented as a limit and not classified as a client error.
