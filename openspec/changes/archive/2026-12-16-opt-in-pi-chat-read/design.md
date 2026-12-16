## Context

The combined Gateway runner already reconciles exact row identities and keeps ProviderWire and inbound SDK evidence separate. Its mounted host exposes the same named-catalog Chat route used by the Pi setup profile. Official Pi 1.8.0 uses the npm `pi` entry point `dist/bundle/cli.js`; upstream tag `v1.8.0` points to `867444aa64f64a5dd69efe74a620530fa5fd37ea`. This profile needs a different proof from recorded matching-SDK replay.

## Goals / Non-Goals

Prepare a single local read profile with a native continuation checkpoint. Do not install, bundle, or execute Pi in routine validation, change product protocol behavior, or imply compatibility with other tools, Pi APIs, or live inference.

## Decisions

- Use the existing Gateway report and matrix executor rather than a separate result schema. No argument or environment switch selects an arbitrary executable.
- Observe the exact catalog POST and its response via a local ingress that forwards only to that mounted route. Use a distinct synthetic catalog key to authenticate the scripted native backend request, and require the native model ID in both requests.
- The workspace file is created with a fresh random token. The task prompt names only the file; the tool call specifies only its path. Preserve the exact assistant call ID and verify the tool role and result ID independently of tool text. Count requests, not CLI logs, to detect extra attempts. Synthetic controls do not enter the recorded provider fixture corpus.
- The matching Vercel `@ai-sdk/openai-compatible@3.0.104` source tag (`73405df977e2a02f363eaec9b004ceff44f49728`) retains the assistant call ID as `tool_calls[].id` and the result ID as `tool_call_id`. The registered umbrella commit identifies the pinned corpus, but its package manifest still says `3.0.103`. No SDK/UI behavior or fixture parity obligation changes.
- Pi's JSON mode can exit zero even after a model error. Require the terminal agent event and successful read event as additional process checks. Offline flags and temporary configuration limit Pi's startup behavior but do not prove filesystem or network confinement.

## Risks / Trade-offs

- Package SRI establishes an expected digest, not the authenticity of an installed dependency closure or its Node runtime. A separately reviewed operator launch must verify the supplied artifact and runtime, isolate filesystem access and egress to the test stack, and observe the actual task process before this row may run. Keep the row unavailable until then.
- The scripted backend is an oracle for a small Chat tool loop, not a substituted CLI or evidence of a live provider.
