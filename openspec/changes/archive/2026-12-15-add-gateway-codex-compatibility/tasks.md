## 1. Provider reasoning metadata

- [x] 1.1 Check what the Anthropic and OpenAI providers expose for reasoning (text, signature, redacted data) in stream parts and in the prompt content they accept back; record the result in design.md and revisit the envelope decision if a signature cannot round trip
- [x] 1.2 Run a thinking-enabled model through the route and record whether reasoning output and replay with tool use work today

## 2. web_search and unsupported client mode

- [x] 2.1 Accept the `web_search` tool and its optional fields, omit it from the provider call, record the unsupported feature warning and counter; refuse a named `tool_choice` that selects it
- [x] 2.2 Accept and drop `web_search_call` input items
- [x] 2.3 Add the `unsupported_client_mode` fixed error document and answer an `additional_tools` input item with it
- [x] 2.4 Add codec tests for each scenario and a handler test that the refusal document is fixed and echoes nothing

## 3. Namespace tools

- [x] 3.1 Decode `namespace` tools with nested `function` tools; refuse nested `custom` and other types
- [x] 3.2 Build the deterministic flat name map (length, characters, collisions, top-level names) and use it for tool declarations and replayed calls
- [x] 3.3 Return calls from flat tools as `function_call` with `namespace` and original `name` in the added, done and terminal items, in streaming and unary output
- [x] 3.4 Fail the stream as invalid provider output when a provider call names no declared tool
- [x] 3.5 Add tests for long names, collisions, an unknown pair and a multi_agent_v1 round trip, and check that the same declared tools flatten to the same names

## 4. Reasoning envelope

- [x] 4.1 Encode reasoning parts and metadata into the versioned envelope on output items, with the `rs_` item id
- [x] 4.2 Decode and restore a replayed reasoning item only for the same provider type and model; drop and count every other case, including oversized and malformed values
- [x] 4.3 Add tests for same model, fallback model change, forged value and size limit; confirm the dropped case does not fail the request

## 5. Docs and evidence

- [x] 5.1 Write the Codex setup in the Responses guide or a Codex guide: provider block, pinned release, model name guidance, `model_catalog_json`, what `web_search` and sub-agents do, and the limits
- [x] 5.2 Update the architecture walkthrough, glossary and README where they describe tools, reasoning or refusals
- [x] 5.3 Add a pinned Codex check against the plugin test host that runs a conversation turn, a shell call with continuation, a namespaced tool call and a shell edit, and keep it out of default CI if it needs a live provider or the Codex binary
- [x] 5.4 Record a run with a live provider and a thinking model, and list every scenario not covered as a limit

## 6. Validation

- [x] 6.1 Run Gateway tests with `-race`, `go vet`, `golangci-lint`, `git diff --check` and `openspec validate --strict`; verify they pass
- [ ] 6.2 Run `mise run parity-check` and the module boundary check; verify they pass
