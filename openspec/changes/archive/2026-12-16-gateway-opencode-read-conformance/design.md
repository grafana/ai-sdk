## Context

The approved Gateway compatibility plan (phase 6B) calls for a real OpenCode
process, mounted Chat Completions, and native marker continuation. The shipped
Connect configuration uses `@opencode/ai/providers/openai-compatible`, a
catalog URL ending in `/v1`, the Gateway bearer environment reference, and
explicit model IDs. Its manual live witness used a broader tool approval mode
and is not evidence for this profile.

The registered Vercel baseline is `@ai-sdk/openai-compatible` 3.0.104.
Its versioned provider sends the key as bearer, and its message-conversion
tests preserve the original call ID in the `role: tool` message's
`tool_call_id`. OpenCode uses its own package, not the Vercel package; no
provider, SDK parity, or frontend wire behavior is changing.

## Decisions

- Use the [official immutable Linux arm64 release archive][release] for OpenCode
  v2.5.1. The published SHA-256 identifies the expected bytes; it does not
  attest to any local artifact. Before a task can start, verify the local
  archive SHA-256, extract only the pinned
  executable entry into an attempt-owned location, and verify the stock
  version inside the isolated environment. No PATH lookup for the client,
  custom executable, download, or binary export.
- Use the shared opt-in attempt boundary and Chat oracle. The profile owns the
  native configuration, headless CLI invocation and OpenCode-specific JSONL
  observations. Verify the exact loopback catalog base, static model selector,
  and environment-only token reference; do not run a model listing, use a
  standing token, or allow a provider fallback to count as evidence.
- Use separate fresh homes and workspaces for the good and negative attempts.
  The launcher must enforce the filesystem and network restrictions before
  execution independently of any client setting. Build the child environment
  from an allowlist: inherited configuration, credentials, simulation, proxies
  and extension overrides must be absent. Never use broad auto-approval to work
  around the stock client's tool policy.
- The scripted backend returns exactly one streamed read tool call. Its final
  positive reply depends on seeing the marker from the file in the native
  tool result under the original call ID. A fresh wrong-marker control retains
  the original call ID but the native oracle rejects it before streaming. The
  control only qualifies when the seeded decoy arrives in the exact OpenCode Read
  output, not when the expected marker is merely absent or echoed in metadata.
  The mounted HTTP rejection and CLI exit 1 must be observed independently.
  OpenCode v2.5.1 can reconcile missed tool and text observations after
  emitting step finishes, so check those parts by their assistant message IDs.
  CLI JSONL and actual exit status complement native proof; they cannot replace it.
- Bound child output capture as it is read. Report only fixed stage codes and
  bounded counters or booleans, never stdout/stderr, client state, tokens,
  marker contents or host paths.

## External Validation

The release acquisition, OpenCode read-only headless settings and actual
isolated positive/negative process runs require operator clearance. An
unavailable prerequisite is not-executed. Synthetic unit tests exercise
configuration and validators only and are never selected agent-row evidence.

The v2.5.1 tag resolves to OpenCode source `d98c6c183c72d0f9aa66108721b2a27c04936df2`.
The native `read` input is `{ "path": "note.txt" }`: the permissions matcher
sees the relative workspace path, not an absolute host path. The v2 runner
projects a terminal provider HTTP code as `error.status` in JSONL.

[release]: https://github.com/anomalyco/opencode/releases/tag/v2.5.1
