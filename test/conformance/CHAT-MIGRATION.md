# Chat command-contract migration ledger

The existing required Chat task still owns every assertion below until cutover.
The unified rows run in shadow and do not establish deployed Grafana or live
provider support. All use the mounted Chat API on the platform test host.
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

The [full shadow job](https://github.com/grafana/ai-sdk/actions/runs/46952639818/job/143718209010)
at `21fcdb4e` verified the then-registered protocol matrix: 32/32 passed and
invoked, with no aggregate errors. The exact Node/R continuation passed and
the corrupt-ID witness independently rejected the changed native ID. The
standalone suite returned exit 0 on the same candidate SHA. See the
[sanitized evidence](https://github.com/grafana/ai-sdk/actions/runs/46952639818/artifacts/15643953106).
The [expanded shadow job](https://github.com/grafana/ai-sdk/actions/runs/48063619952/job/147467875286)
passed all 33 mounted rows, the exact Node/Responses continuation and its
corrupt-ID witness, and the legacy suite on the same `4484853a` candidate.
The [sanitized report](https://github.com/grafana/ai-sdk/actions/runs/48063619952/artifacts/16168648382)
includes all eight token-limit attempts. That evidence predates the additional
native mode, tool-declaration, and continuation-order checks. The platform
cases below remain legacy-owned; this is not a cutover.

## Platform assertions kept in the legacy suite

| Legacy source | Client / backend | Assertions kept for platform cutover |
| --- | --- | --- |
| Go `TestOfficialSDKRealCommand/stream remains incremental and cancellation reaches backend`; Node `holdNext` / cancellation / recovery | Go/R; Node/R,C | First `hello` while upstream stays open; client abort, native disconnect and one attempt; Node successfully recovers on the next request |
| Go `auth resolution route and safe failure` | Go / R | Typed 401 and zero attempts, typed 404, undeclared/wrong-method routes, 503 and safe upstream error redaction |
| Go `TestOfficialSDK_CloudAccess` | Go / R | Namespace service account rejected before invocation; platform-minted internal service credential succeeds with `hello` and exactly one native hit |
| Go `TestOfficialSDK_HostDeadline` | Go / R | Host deadline wins before SDK deadline; bounded error, one attempt and native disconnect |
| Node `unary` key-redaction assertion; Node `failNext` / `toolFallback` | Node / R,C,A for redaction; A → A for fallback | No leaked native credential; pre-output 503 selects the alternate Anthropic model and consumes exactly two attempts; follow-on tool call finishes (without a second forced failure) |
| Node `truncateNext` on `public/fallback` | Node / A → A | SDK rejects after visible `hello`; no replay, exactly one attempt |
| Go `startCommandWithOptions` / `TestMain`, Node shared host lifecycle | Per case | Bounded startup and clean process exit, Go stderr credential absence, no race reports, closed connections and cleaned resources |
| `catalog_test.go` → `TestOfficialSDK_StackCatalog/{self-hosted,cloud}` / `saveSDKCatalog` | Go / R | Catalog save returns 201; distinct secure credential and isolated test endpoint/CA; alias resolves to `gpt-4o`, unary and streamed completions redact key, visible text/terminal/usage, exactly two catalog calls and zero operator calls; cloud namespace rejects with 400 and self-hosted resolves `gpt-4.1` with only one operator call; bounded cleanup and no race reports |
