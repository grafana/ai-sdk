# Chat command-contract migration ledger

The mounted inbound lane owns the Chat assertions below through the required
`race` check. All Chat rows use the platform test host; they do not establish
deployed Grafana or live-provider support.
Protocol rows use the self-hosted topology and synthetic offline backends.
Their integration and backend translation assertions do not establish native
byte parity; no recorded or upstream input was changed or substituted.

## Row keys

Use `--row inbound/<scenario>/<backend>/<client>`, replacing the abbreviations
below with these exact keys. For example, Go / R with `chat-unary-identity`
expands to `inbound/chat-unary-identity/openai-responses/openai-go`.

| Key | Row segment |
| --- | --- |
| Go | `openai-go` (v3.108.0) |
| Node | `openai-node` (7.65.0) |
| R | `openai-responses` |
| C | `openai-chat-completions` |
| A | `anthropic-messages` |
| R → R/C/A | `openai-responses-to-` followed by the target segment; ordered primary then fallback |
| C → C | `openai-chat-completions-to-openai-chat-completions`; two independently configured compatible backends |

Every scripted request checks the exact native path, backend credential role,
resolved model, and attempt count. Storage is disabled on R/C native requests.
Negative requests that are refused before routing expect zero attempts. Native
counts, paths, and credential roles are checked independently of the SDK.

## Initial overlap

| Legacy file / assertions | Client / backend | Row and replacement assertions |
| --- | --- | --- |
| `command_test.go` → `TestOfficialSDKRealCommand/stream` (no tools) | Go / R | `chat-text-stream`: clean iteration, one choice with `hello`, one `stop`, requested usage-only total 5 |
| `command.test.ts` → `openai` / `withTools=false` stream | Node / R | `chat-text-stream`: `hello`, one `stop`, requested usage-only total 5; Node's original model separately covered by `chat-tool-stream` |
| Both command files → synthetic Responses handler native path and backend auth | Go and Node / R | `chat-text-stream`: one translated `POST /v1/responses`, native bearer role, resolved model, input, `stream:true`, `store:false` |

Both rows passed the [initial Linux job](https://github.com/grafana/ai-sdk/actions/runs/46944311297/job/143687933708)
at `eb2e4621`: 2/2 cold, 2/2 warm, and the filtered Node rerun 1/1. They
are not raw `[DONE]`, held-open incrementality, tool, fallback or catalog tests.

## Go protocol assertions

| `command_test.go` source | Row / client / backend | SDK and native replacement assertions |
| --- | --- | --- |
| `TestOfficialSDKRealCommand/unary and native identity` | `chat-unary-identity` / Go / R | Native ID, `gpt-4.1`, creation time, `hello`, usage 5; native model and storage |
| `warning extension through official SDK` | `chat-warnings` / Go / R | Parse the raw `grafana` extra field; first unary warning is `seed`; individual stream chunk exposes parsed extension, clean SDK iteration and close |
| `raw semantic defaults across modes` | `chat-semantic-defaults` / Go/raw / R | Raw 12-case unary/stream matrix (null/false storage × null/false/true strictness); streamed `[DONE]`; backend storage remains false and tool strictness tracks the override; SDK `store:true` gives typed 400 with no additional attempt |
| `tools strict default and continuation` | `chat-tool-continuation` / Go / R | One SDK tool and `tool_calls` terminal; use the actual returned ID; second response `hello`; first native tool strictness defaults false, two ordered requests, and the native call and output IDs match with result `sunny` |
| `stream` (tools variant) | `chat-tool-stream` / Go / R | SDK accumulator, one tool and semantic `{"city":"Rio"}` after split native deltas, requested usage 5 and clean close |
| `structured and reasoning` | `chat-structured`, `chat-reasoning` / Go / R | Valid structured result and strict format; successful call on `o3-mini` with native `reasoning.effort:"high"` |
| `structured strictness and invalid output` | `chat-structured`, `chat-structured-invalid` / Go / R | Valid result and native format name `answer` with omitted/false/true strictness; invalid schema result gives typed unary 502 and an SDK stream-iteration error |
| `TestOfficialSDK_HeterogeneousFallback` | `chat-parallel-fallback` / Go / R → C | Unary native ID/model and one tool, streamed fallback ID/creation time and accumulated tool; four ordered attempts; canonical `parallel_tool_calls:false`, no camel-case alias, storage disabled on both dialects |
| `TestOfficialSDK_AnthropicFallback` | `chat-parallel-fallback-anthropic` / Go / R → A | Unary native ID/model/text or one tool and usage 5, tool continuation returns `hello`; clean streamed ID, text or assembled arguments and usage 5; ten ordered attempts, native Responses storage and Anthropic `disable_parallel_tool_use`, path and key; native continuation matches tool ID and result |

## Node protocol assertions

| `command.test.ts` source | Row / client / backend | SDK and native replacement assertions |
| --- | --- | --- |
| `unary` | `chat-unary-identity` / Node / R, C, A | Per-backend native ID/model, text and usage; original `gpt-4o-mini` R and C models, native route/credential and R/C storage |
| `warned` / `warningStream` | `chat-warnings` / Node / A | Unsupported `seed` warning in unary, individual chunk warning, native model and ID on chunks |
| `mixed` (unary and stream) | `chat-parallel-fallback` / Node / R → R, C, A | Tool finish in both modes and streamed fallback ID; exactly two attempts per mode; primary R and fallback R/C storage and canonical `parallel_tool_calls:false` with no camel alias; A uses `disable_parallel_tool_use` |
| `public/token-fallback` loop | `chat-token-limit-fallback` / Node / C → C | Unary and streamed `hello` for inbound `max_tokens:17` and `max_completion_tokens:29`; eight ordered native attempts, always `reasoning` then `legacy` per call; primary opts into `max_completion_tokens`, fallback sends default `max_tokens`, and each attempt omits the opposite field |
| `partial`, `partialStream`, unary `empty` | `chat-partial-and-empty` / Node / C | Exact incomplete `{"city":` arguments with `length` in unary and stream; separate empty text with successful `stop` |
| `called` / `continued` | `chat-tool-continuation` / Node / R, C, A | Real SDK tool call `call_weather`, actual returned ID used for `sunny`, second-turn text `hello`; matching native `function_call_output.call_id`, Chat `tool_call_id`, or Anthropic `tool_result.tool_use_id`, with two requests |
| `withTools` loop | `chat-tool-stream` / Node / R, C, A | Original models, one finish and usage 5 in each mode; plain text or parsed assembled tool arguments |
| `n:2` rejection | `chat-multiple-choices-refused` / Node / R, C, A | Typed SDK 400 with no native attempts |
| `emptyArgumentsNext` | `chat-empty-tool-args` / Node / A | Native empty input emits exactly one `{}` SDK argument fragment and a single `tool_calls` finish |
| `completion` / `parsed` | `chat-structured` / Node / R, C | Valid JSON and real Zod SDK helper projection; R native schema name and strictness; C keeps the original non-opted-in topology, native `json_object` and SDK unsupported-schema diagnostic; original paths, keys and storage |

## Shadow verification

The [first shadow job](https://github.com/grafana/ai-sdk/actions/runs/46947943237/job/143701265120)
at `a623fd0c` checked the two initial text rows and the new Node/R continuation
(3/3 cold), reran the exact continuation (1/1 warm), and ran the legacy task
at the same candidate SHA (exit 0). The sensitivity test passed the captured
SDK outcome and native requests through the row's own assertions, then changed
only the observed outbound result ID: the native assertion rejected it while
the SDK outcome still passed.

The retired source files, including the later token-limit case, are available
in the [target reference tree](https://github.com/grafana/ai-sdk/tree/ee2ccc4d9c2e5a2b1888562711a488f78cc50064/ai-gateway/test/openai-chat-completions-adapter).

The [full shadow job](https://github.com/grafana/ai-sdk/actions/runs/46952639818/job/143718209010)
at `21fcdb4e` verified the original protocol inventory: 32/32 passed and
invoked, with no aggregate errors. The exact Node/R continuation passed and
the corrupt-ID witness independently rejected the changed native ID. The
standalone suite returned exit 0 on the same candidate SHA. See the
[sanitized evidence](https://github.com/grafana/ai-sdk/actions/runs/46952639818/artifacts/15643953106).

That 32-row run predates the token-limit fallback case added to the legacy
suite. On the [updated parent](https://github.com/grafana/ai-sdk/actions/runs/48063619952/job/147467875286)
at `4484853a`, all 33 protocol rows (including the token-limit row) and the
complete standalone suite passed on one checkout; see the
[report](https://github.com/grafana/ai-sdk/actions/runs/48063619952/artifacts/16168648382).
The [restacked required check](https://github.com/grafana/ai-sdk/actions/runs/48063615280/job/147467947660)
verified 43/43 inbound rows on merge checkout `433715da`. The 33-row parent
overlap, historical 42-row cutover, and restacked replacement check are
separate evidence; none is a dual run of all 43 rows.

## Platform assertions

The rows below are synthetic and use the mounted platform test host; Cloud
means simulated access mode. The
[reviewed Chat inventory](tools/gateway-chat-required-ids.txt) is independent of
scenario registration.

At `ba3ceda8`, the [Linux shadow job](https://github.com/grafana/ai-sdk/actions/runs/46956731066/job/143733003863)
recorded [sanitized evidence](https://github.com/grafana/ai-sdk/actions/runs/46956731066/artifacts/15648011495):
42/42 inbound rows passed from a cold Go build cache (302.07 s), the exact
continuation and compatible cancellation reruns passed (9.57 s and 9.53 s),
and the unchanged Go/Node standalone task exited 0 on the same clean SHA
(57.63 s). The witnesses rejected a normal compatible terminal response as
disconnect evidence, a missing registered or observed row, and an extra
fallback attempt appended to the actual post-output capture.

| Legacy source | Row / client / backend | SDK and native assertions |
| --- | --- | --- |
| Go `TestOfficialSDKRealCommand/stream remains incremental and cancellation reaches backend`; Node `holdNext` / cancellation / recovery | `chat-cancellation` / Go/R; Node/R,C | First `hello` while native is held open; the host records the actual SDK connection abort against the still-open native response before forwarding cancellation. The driver waits for incomplete native disconnect before teardown within 1s Go/2s Node, one native stream attempt. Node waits for disconnect, then proves one successful unary recovery. Legacy compatible `holdNext` ended normally; normal completion now fails the disconnect witness. |
| Go `auth resolution route and safe failure` | `chat-auth-route-safe-failure` / Go/R | Typed 401 and 404, two unauthenticated GET probes with 4xx/no private body, two authenticated probes to distinguish missing `/v1/models` from wrong GET on `/v1/chat/completions`. No native attempt on any rejection. One native 503 with a private marker, typed SDK 503 and marker absent from its error. |
| Go `TestOfficialSDK_CloudAccess` | `chat-cloud-access` / Go/R | Namespace service account typed 400 before invocation. Host credential mint returns 200; SDK uses `X-Access-Token` without Authorization, receives `hello`; one native hit. |
| Go `TestOfficialSDK_HostDeadline` | `chat-host-deadline` / Go/R | Held unary, 10s host deadline with 15s client context still live, SDK 504 around the host deadline, one native attempt and disconnect observed within 1s before teardown. |
| Node `unary` key-redaction assertion | `chat-unary-identity` / Node/R,C,A | Backend key absent from SDK JSON before artifact redaction. |
| Node `failNext`, `recovered` and `toolFallback` | `chat-pre-output-fallback` / Node/A → A | Sonnet 503, Haiku `hello`, two ordered native attempts; next tool request on primary returns `tool_calls` without a second forced failure. |
| Node `truncateNext` on `public/fallback` | `chat-post-output-no-replay` / Node/A → A | SDK iteration rejects after exactly `hello`; no successful terminal and exactly one native attempt (primary only). |
| Go `startCommandWithOptions` / `TestMain`, Node shared host lifecycle | All mounted rows | Bounded readiness/cleanup, graceful zero exit, no native key in raw host stderr or race report, close fixture listeners and remove invocation build/CA files. |
| `catalog_test.go` → `TestOfficialSDK_StackCatalog/{self-hosted,cloud}` / `saveSDKCatalog` | `chat-catalog-self-hosted`, `chat-catalog-cloud` / Go/R | Mounted save 201, isolated native authority via local CA, distinct saved key and operator key. `chat` alias resolves to `gpt-4o` on unary and all stream chunks, `hello`, single `stop` and one usage-only 5; no key in raw capture. Exactly two catalog native hits and zero operator hits on catalog calls. Separate namespace call reaches `gpt-4.1` only in self-hosted (one operator hit), or typed 400 in Cloud (zero operator hits). |

## Cutover and rollback

- [Phase A final shadow](https://github.com/grafana/ai-sdk/actions/runs/46959341986/job/143742579738):
  42/42 inbound rows and both exact reruns passed; legacy exit 0 on the same
  clean checkout (`e34f0f24`).
- [Dual enforcement](https://github.com/grafana/ai-sdk/actions/runs/46961377449/job/143750172935):
  legacy and all 42 inbound rows passed under one required `race` check on
  merge checkout `807be083` (PR head `a0af8438`).
- [Missing-row witness](https://github.com/grafana/ai-sdk/actions/runs/46963569127/job/143758178599):
  legacy passed and the inbound step failed on merge checkout `98c3ae43`.
  The [same-tree report](https://github.com/grafana/ai-sdk/actions/runs/46963569127/artifacts/15652610067)
  recorded the sole error: missing `inbound/chat-catalog-cloud/openai-responses/openai-go`.
- [Restored dual enforcement](https://github.com/grafana/ai-sdk/actions/runs/46965395523/job/143764888864):
  legacy and 42/42 inbound rows passed again on merge checkout `f19f8938`.
- [Post-retirement race](https://github.com/grafana/ai-sdk/actions/runs/46971153766/job/143786030245):
  general race tests, frozen install, and all 42 inbound rows passed with no
  standalone step. The verifier identified actual checkout `3f6dde88` (PR
  head `78813013`). The [PR-head artifact](https://github.com/grafana/ai-sdk/actions/runs/46971153766/artifacts/15655043100)
  separately retains the mounted row evidence and exact reruns.

The historical dual-enforcement rollback point is
`1cf4e830e225ea884e2de4c58b15928d0cc37edc` (same tree as `a0af8438`).
Do not reset to that tree: it predates the token-limit assertion and later
dependency updates. If the replacement fails after cutover, halt promotion
and restore the standalone suite, invocation and workspace entries from the
actual retirement parent in a reviewed revert, reconciling later changes.
Keep the required `race` context and verify a frozen install and the complete
restored legacy suite, including token-limit fallback, before resuming. Recheck
status applicability and rerun `race` on the actual checkout after retargeting.
