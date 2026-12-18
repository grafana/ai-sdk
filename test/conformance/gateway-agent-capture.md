# Recorded coding-agent HTTP replay

The inbound lane replays requests captured from pinned stock agents. It starts
an offline Gateway and creates a real `ModelCatalog`, then sends every enrolled
request in capture order. It does not launch an agent or call a live provider.
It compares client-visible output and the native request; the separate official
SDK rows check incremental delivery and are the compatibility preview's SDK
witnesses.

```sh
mise run gateway-conformance -- --lane inbound
mise run gateway-conformance -- --row inbound/claude-code/claude
```

A replay row can verify a mixture of compatible exchanges and named known
failures. In `replay.json`, a known failure lists owning issues and the exact
observed differences. A missing or changed difference fails the regression
check; a matched known failure is not evidence of compatibility. Setup,
credential, or replay-integrity failures never count as known failures. For
pre-native refusals with a generic protocol error, a separate admission
control removes only the named unsupported shape; it must reach the backend.
The control does not establish native equivalence for its altered request.
For Messages, the evidence shows captured and native paths and beta sets.
Ignored inbound query parameters and client-only betas are not passthrough
requirements. Missing capability betas for context and thinking are recorded
with their owning gaps.

## Captured cases

| Agent | Native reference | Observed exchanges |
| --- | --- | --- |
| Claude Code 2.1.326 | Anthropic, Claude Sonnet 4.6 | Model discovery, Read and signed-thinking continuation |
| Pi 1.8.0 | OpenAI Chat, GPT-4.1 mini | Read and continuation |
| OpenCode 2.5.1 | OpenAI Chat, GPT-4.1 mini / nano | Read and continuation, uncapped title attempt and fallback |
| Codex 0.164.0 | OpenAI Responses, GPT-5.4 mini | Local read and continuation with namespace tools and cached web search |
| Pi 1.8.0 | OpenRouter Chat, DeepSeek V4.1 Flash and Kimi K2.6 | Read and continuation for each model |
| OpenCode 2.5.1 | OpenRouter Chat, DeepSeek V4.1 Flash | Read, uncapped title and reasoning-bearing continuation |

The Claude run did not observe a startup HEAD probe, a count-tokens request,
or a background model request. The Codex run did not observe model catalog
discovery or a title request. No made-up traffic fills those slots. OpenRouter
replay uses the `openai-compatible` backend for the Chat dialect; it does not
claim deployed OpenRouter support. Native response files retain provider wire
bytes, including reasoning, billing metadata and errors. These acquisitions
were made while the recorder was under development; `checkoutRevision` records
the checkout's HEAD at acquisition, not a claim that it contained the recorder.
New capture plans also bind `captureSourceSHA256` to the launcher, forwarder,
sandbox and shared recording code.

## Capture locally

Obtain approval for a live recording. Use a clean recorder checkout and do
not change it during preflight or capture. Use a trusted, already-present
Linux arm64 glibc image with Node 24 or later. Only use the approved default local
Docker daemon, with no context or daemon override. The launcher will not pull
an image, mount a host workspace or personal configuration, or fall back to a
less restricted runtime. The operator, not the launcher, verifies the host
policy that prevents remote daemon selection. Stop if that policy refuses
or cannot guarantee a local daemon.

First stage the official release without a provider key. The CLI verifies
Claude's signed release manifest and each archive's published digest. It
rechecks the pinned bytes before mounting the artifact, and checks the exact
CLI version and confinement before the task starts.

```sh
cd test/conformance/tools
node --import tsx gateway-agent-capture.mts --agent pi --download "$STAGE/official"
args=(--agent pi --artifact "$STAGE/official/pi-linux-arm64.tar.gz"
  --image "$LOCAL_IMAGE_ID" --output "$STAGE/new-capture")
node --import tsx gateway-agent-capture.mts "${args[@]}" --preflight
```

Use the preflight SHA-256 to run the same plan. Inject the provider key only
into the forwarder process via a one-shot credential broker, not into shell
history, the image, or the agent environment. For a broker that only forwards
arguments and working directory, put any required proxy settings after its
command separator. For example, with `chat-secret`:

```sh
chat-secret "$BROKER_ALIAS" -- env HTTPS_PROXY="${HTTPS_PROXY:-}" \
  node --import tsx gateway-agent-capture.mts "${args[@]}" \
  --approve-plan "$PLAN_SHA256" --confirm-local-daemon
```

Use an Anthropic key for Claude Code and an OpenAI key for the native Pi,
OpenCode, and Codex runs. `--openrouter` selects the separate OpenRouter key
for Pi or OpenCode; use a model admitted by the account policy. The forwarder
does not use or accept client-supplied provider-routing overrides. Profiles
may use `--model` and `--small` to select the main and auxiliary models.

The forwarder admits at most ten requests and stops after 180 seconds.
It leaves omitted output caps absent (`outputTokenCap: null` in capture
metadata). Containers have no egress of their own; the CLI sees only its
loopback listener and disposable key. Codex delegates confinement to Docker
because its nested command sandbox cannot run with these container flags. Its
inner `danger-full-access` setting and the pinned provider's cached-only
web search are documented in the capture profile; Docker remains networkless,
non-root, and read-only with capabilities dropped.

## Verify before enrollment

```sh
mkdir -p "$STAGE/bin"
(cd ../../../ai-gateway && GOFLAGS=-tags=gatewaytest bash scripts/build-command-contract.sh "$STAGE/bin")
node --import tsx gateway-agent-replay.mts \
  --capture "$STAGE/new-capture/pi" --bin-dir "$STAGE/bin"
```

Responses replay uses the test TLS trust build tag shown above. Review the
capture and verify its task and provenance. Copy the screened
bundle unchanged into `test/conformance/testdata/inbound/agents/` and add a
`replay.json` entry for every exchange. Record only observed differences with
owning issues. Run the exact inbound row and the full inbound lane. Do not
commit agent binaries, full process output, account settings, or broker data.
