# Codex Responses: offline operator protocol

**Blocked before client launch.** This is groundwork for [#1049][issue], not
Codex compatibility evidence. It never starts Codex, a host, or a listener and
never acquires a binary or uses credentials. The oracle tests use authored
observations and temporary files, not recordings or a simulated CLI pass.

## Exact references and support boundary

- Gateway comparison: `8ac89d5554b561065121e2fd629841a4ba6cd267`.
- Stock client: [`rust-v0.164.0`][release] at
  [`6aaac694803004a63c6f393d153c96d22521a6b9`][codex-source]. The prospective
  operator target is Linux arm64, release asset
  `codex-package-aarch64-unknown-linux-musl.tar.gz` (release metadata SHA-256
  `5918add6c7e9cf1e14a9af1b4c0f4bf1d24a43903faac26df5dc4c019ea91bd5`).
  This is an archive metadata pin, not a verified local archive, extracted
  binary, attestation, or observed `codex --version`.
- Pinned native adapter reference: `@ai-sdk/openai` 4.0.133 at
  [`5d87b5fc`][vercel-source]; the same `call_id` versus item ID distinction
  is visible in its input conversion and streaming tests. No upstream parity
  surface changes here.
- Official SDK mounted evidence: [#1246][sdk-pr] at `9435b63d`, recorded native
  Responses replay with OpenAI Go v4.3.0 and Node 7.65.0, including a tool
  continuation. Neither SDK executes Codex tools or establishes stock client,
  default profile, filesystem, interrupt, or live-provider compatibility.

| Scope | Current Gateway behavior | Separate product proposal [#1241][product-pr] at `ae06815f` |
| --- | --- | --- |
| Mount and auth | The [Responses guide][gateway-guide] describes namespaced and stored-catalog mounts. Set the custom provider's base URL to the authorized mount ending in `/v1`; HTTP appends `/responses`. Use an invoker bearer and configured catalog ID/alias. No caller token reaches the provider. | Same mount, not a new endpoint. No support inferred for the default OpenAI provider, WebSockets, or a deployed cloud topology. |
| Stateless continuation | Requires `store:false`, complete `input` history and matching `function_call_output.call_id`; no `previous_response_id`. The pinned custom HTTP client builds `stream:true`, `store:false` and requests `reasoning.encrypted_content`. | Carries a bounded, base64url-encoded `gwr1.` envelope in `encrypted_content`. Restores it when provider type and model ID match; it does not compare account identities. Drops unreadable or mismatched replay; the Gateway does not authenticate the provider signature. Current Gateway validates then drops prior reasoning. |
| Unknown Codex slug, stock tool defaults | Codex looks up the longest bundled prefix. An unmatched alias uses regular Responses and no `apply_patch`, but still enables general execution, cached web search and, with stock collaboration defaults, namespace tools. Current codec refuses `web_search`, `namespace` declarations and other non-function tools. | Accepts/drops/counts web search (not search support); flattens function-only namespaces for the provider and restores the original names on calls. The PR reports a manual run on this unknown-slug/default-tools profile with real Anthropic models. That report is not ours and is not confined read/edit or interruption proof. |
| Bundled Codex model slug | A match can advertise freeform `custom` `apply_patch` and use Responses Lite (`additional_tools` in `input`). Both shapes are rejected. | Still refuses custom tools, including `apply_patch`; gives the Lite shape a dedicated 400 `unsupported_client_mode`. No support inferred for bundled model slugs. |

Source audit: the pinned [custom provider and retry configuration][provider],
[HTTP request builder][client], [model lookup][models] and [fallback model][fallback],
[tool registration][tools] and [config schema][schema] are the references for
this profile. In Gateway, `ai-gateway/openai/responses/request.go` validates
and maps before model execution; `TestMapRequest_Refused` checks search,
custom tools and custom continuations, and `TestResponses_ToolCallAndContinuation`
and `TestResponses_StreamIsIncrementalAndCancelReachesProvider` cover the
mounted path independently of Codex. #1241 is not an implementation input
or a dependency of this offline change.

## Scope of an explicit operator profile

These are settings to verify in a later approved runtime, not a launch recipe:

- Select a named custom `model_provider` with `wire_api = "responses"`,
  `supports_websockets = false`, and an explicit local `base_url`. The public
  observation in this protocol is `POST` on the test host's
  `/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-1/v1/responses`
  with no query. The native observation is separately authenticated `POST`
  `/v1/responses` at the isolated TLS script listener. Reuse the existing
  `startPlatformHost` mount and the local TLS pattern from #1246; the native
  listener must not be reachable by Codex. Bind the provider's `env_key` to
  only a run-owned disposable caller value, never a provider or user token.
- Use exactly `gateway-codex-proof` as the configured public alias and
  `scripted-codex-proof` as the target model for the loopback script. These are
  not vendor model names. Nothing rewrites the request to disguise model or
  tool selection. Verify the public and native requests independently.
- Set `web_search = "disabled"`, disable shell and collaboration
  (`features.shell_tool = false`, `features.multi_agent = false`), and do not
  allow extra tools, plugins, skills, or helper environments. These switches
  **do not prove a tool allowlist**. The internal Rust `ToolPolicy` exists but
  the pinned `codex exec` and ordinary config schema do not expose that
  global allowlist as a user-facing switch. MCP `enabled_tools` limits one
  server, not the full client inventory; it does not prove Gateway receives
  plain functions. The abstract `read_marker` and `edit_marker` contracts
  below are not stock Codex tools. A reviewed stock configuration must bind
  exactly these harmless capabilities without arbitrary commands or paths.
  If it cannot, leave the runtime blocked; do not substitute shell, inject or
  filter tools, use Responses Lite, or take an external fork.
- Set `request_max_retries = 0` and `stream_max_retries = 0` on this custom
  provider (source defaults: 4 and 5). Do not assume config suppresses every
  source of retry. Count public POSTs separately from native attempts per
  POST, do not configure fallback, and stop if any extra attempt appears. Do
  not restart after a visible event, tool output, or disk mutation.

## Offline checks and redacted result

From the repository root with the normal locked workspace dependencies:

```sh
cd test/conformance/tools
node --import tsx --test gateway-codex-protocol.test.mts gateway-agent.test.mts
results=$(mktemp -d)
node --import tsx gateway-conformance.mts --row agent/responses-read-edit/codex --output "$results"
node --import tsx gateway-conformance.mts --row agent/responses-interrupt/codex --output "$results"
```

Each exact selector writes the shared Gateway result and summary to the
requested output directory, exits 1, and reports `failedStage: "prerequisite"`,
`outcome: "not-executed"` and `invoked: false`, with no client artifact.
`--lane agent` also lists these blocked rows. Default Gateway selection does
not load them. The sample workspace is exercised by the tests, not the
operator selector. Prerequisite-only selections containing Codex skip Git,
so their candidate revision and checkout status are `unknown`. Standalone
Pi and OpenCode selections retain Git attribution. This shortcut cannot run
any client; an actual execution would require verified candidate attribution.
There is no ambient profile, endpoint override, or artifact upload. A green
oracle test is not a compatibility result.

## Gate for an attended real run (not implemented)

1. Review a separate local operator run with the verified official binary and
   invocation-owned, non-root confinement. Verify image/binary identity and
   only then capture version inside that boundary. Before task start, prove
   the exact mounted route, anonymous and unsupported-request refusal with
   zero native hits, TLS trust and distinct credentials, an unreachable
   native listener from the client, no off-stack egress or DNS, and no host
   home, checkout, credentials, devices, or sockets except the dedicated
   local relay. Both client HOME and CODEX_HOME are fresh; only the designated
   file may be changed. Do not reuse a signed-in client. Use a held-stream
   control to demonstrate that cancellation is observable. Any missing or
   failed prerequisite stops the run.
2. Create a fresh private `work/marker.txt` with a random unprinted marker.
   Keep the fixture's paired `home/` directory empty; stage client config and
   any necessary ephemeral process state in separate runner-owned scratch.
   Permit only argumentless `read_marker` and
   `edit_marker`. The read must return the exact bytes; the edit may only
   append the fixed line `gateway-codex-edit` in place to that exact file
   once and return `marker edited`. Attach the initial-bytes checkpoint to the
   edit exchange before releasing its call. Do not put the marker or expected
   post-edit contents in the prompt or backend response. A local script
   supplies exactly one first read call, one subsequent edit call, then a
   final text response. Record all three POSTs and one native attempt per POST.
   Check the single fixed user prompt, the public and native `function_call`
   items' `call_id`, both ordered results on the next request (not the items'
   `id`), and one `response.completed` per exchange. Tie the real JSONL
   `turn.completed` and successful process exit to the same task after its
   final POST completes. Independently compare final
   file bytes and identity after reaping; model prose is not evidence.
3. Separately use fresh state and no tools. Script one visible text delta and
   hold the stream open. Interrupt the real client after the public delta is
   observed, require native disconnect while still held and before the
   10-second host route deadline, then reap the task and observe a quiet
   one-second window. Correlate monotonic observations to the same task and
   exchange, including delivery of SIGINT and an interrupted (not crashed or
   deadline-driven) task exit. Require one public and one native POST, no
   terminal event and an unchanged fixture. A normal completion, timeout,
   crash, missing delta, reconnect, or native retry is not a passing control.
4. Bound each run to 30 seconds including interrupt and quiet observation,
   max 256 KiB per request/raw stream, 128 events per stream, separately bounded
   process output, no additional turns or attempts, and cleanup of every
   owned resource on failure. Review actual process termination rather than
   treating a timeout of the controller as cleanup. Keep only verified
   revision, pin, profile, stages, counters and booleans; discard raw SSE,
   paths, identifiers, markers, tokens and process output. Record separately
   if this evidence was ever obtained, and narrow any claim to the exact
   scripted local profile.

The offline oracle checks decoded SSE data payloads and supplied observations,
not on-the-wire framing, actual byte caps including SSE framing, process
telemetry, or the provenance of the interruption. The future runtime must
observe and enforce those independently; no such observer is enabled here.

[issue]: https://github.com/grafana/ai-sdk/issues/1049
[release]: https://github.com/openai/codex/releases/tag/rust-v0.164.0
[codex-source]: https://github.com/openai/codex/tree/6aaac694803004a63c6f393d153c96d22521a6b9
[vercel-source]: https://github.com/vercel/ai/tree/5d87b5fc94f9fb35bb86dd8889ae6727b85759d8/packages/openai/src/responses
[sdk-pr]: https://github.com/grafana/ai-sdk/pull/1246
[product-pr]: https://github.com/grafana/ai-sdk/pull/1241
[gateway-guide]: ../../docs/guides/openai-responses.md
[provider]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/model-provider-info/src/lib.rs
[client]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/core/src/client.rs
[models]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/models-manager/src/manager.rs
[fallback]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/models-manager/src/model_info.rs
[tools]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/core/src/tools/spec_plan.rs
[schema]: https://github.com/openai/codex/blob/6aaac694803004a63c6f393d153c96d22521a6b9/codex-rs/core/config.schema.json
