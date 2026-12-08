## Mounted inbound validation

[Linux candidate job](https://github.com/grafana/ai-sdk/actions/runs/46944311297/job/143687933708)
and [evidence artifact](https://github.com/grafana/ai-sdk/actions/runs/46944311297/artifacts/15642010450)
at checkout `eb2e4621`. The plugin and host were built with the existing race
builder; no Grafana image or live provider was used.

| Invocation | Scope | Invoked and passed | Wall time | Peak RSS |
| --- | --- | --- | --- | --- |
| Full inbound, empty Go build cache | `full-lane` | 2/2 | 254.84 s | 2,684,960 KiB |
| Full inbound, reused Go build cache | `full-lane` | 2/2 | 13.89 s | 2,201,364 KiB |
| Exact Node row | `filtered` | 1/1 | Not measured | Not measured |

The official OpenAI Go v3.108.0 and Node 7.65.0 clients each returned
`hello`, one choice, one terminal `stop`, usage 5, and a clean SDK end.
Each row observed exactly one `POST /v1/responses`, model `gpt-4.1`,
user text `hello`, `stream:true`, `store:false` and a matched, redacted
native credential. The reports have no aggregate errors.

Focused tests independently inject missing, duplicate, unexpected and
uninvoked results and bad native path/storage/auth or terminal state.
Typecheck, baseline validation, workflow checks and strict change validation
passed locally. Repository-wide strict spec validation reported the same five
pre-existing failures before and after synchronization. The Linux direct
conformance and required legacy Chat race job
passed at this head. The local race-enabled build could not run in the Darwin
sandbox; a local setup failure was reported as two missing/unexecuted rows
rather than as an SDK failure or success. The Linux timings compare Go build
cache state, not the provider module/package caches or Grafana-image startup.

This does not validate the full ProviderWire matrix, ingress raw `[DONE]`
framing, live provider behavior or any additional adapter, host or scenario.
