# Chat command-contract migration ledger

The existing required Chat task owns all assertions below until cutover. This is
an assertion inventory, not a support matrix or permission to delete tests.
All rows below use the platform test host and the mounted Chat API unless noted.
`R`, `C` and `A` mean native OpenAI Responses, OpenAI-compatible Chat and
Anthropic Messages, respectively. An arrow between native backends is an ordered
fallback chain, not a second inbound API.

## Initial overlap

| Legacy file / assertion group | Client and backend | New row / assertions | Verification |
| --- | --- | --- | --- |
| `command_test.go` → `TestOfficialSDKRealCommand/stream` (no tools) | Go / R | `inbound/chat-text-stream/openai-responses/openai-go`: clean SDK iteration, one choice with `hello`, requested usage total 5 | Verified on Linux in both full inbound runs (see below) |
| `command.test.ts` → `openai` / `withTools=false` stream | Node / R | `inbound/chat-text-stream/openai-responses/openai-node`: `hello`, one terminal reason, usage 5 | Verified on Linux in both full runs and the exact Node rerun |
| Both command files → synthetic Responses handler native path and backend auth | Go and Node / R | Both rows assert the translated `POST /v1/responses` and backend bearer credential, with alias-resolved model, user input, `stream:true`, `store:false` and exactly one request | Native request and credential role verified on Linux; wrong native request and inbound-token substitution rejected in focused tests |

The [Linux job](https://github.com/grafana/ai-sdk/actions/runs/46944311297/job/143687933708)
verified both full inbound runs (2/2 each) and the filtered Node rerun (1/1)
at `eb2e4621` under the platform test host. See the
[reports](https://github.com/grafana/ai-sdk/actions/runs/46944311297/artifacts/15642010450).

The new SDK assertions also require `stop` and one usage-only chunk. This is
not a raw `[DONE]`, held-open incrementality, tool, fallback or catalog check.
The Node legacy backend uses `gpt-4o-mini`; the shared scenario uses the Go
case's `gpt-4.1`. Carry forward the Node identity assertions separately.

## Protocol rows in shadow validation

All protocol rows use the mounted Chat route on the self-hosted platform test
host. The ordered responses are synthetic, not immutable provider recordings.
A native translation check does not establish byte parity with a vendor API.

| Legacy source | Client / backend | Replacement row and assertions | Verification |
| --- | --- | --- | --- |
| `command.test.ts` → `openai` → `called` / `continued` | Node / R | `inbound/chat-tool-continuation/openai-responses/openai-node`: real SDK returns `call_weather` and sends its tool result; exactly two native Responses calls use the backend credential and `store:false`; the native `function_call` and `function_call_output` agree on the ID and carry `sunny` | Local oracle rejects a corrupt result ID; mounted candidate verification pending |

## Go command assertions still owned by legacy

| `command_test.go` source | Backend | SDK / inbound assertions to migrate | Native / lifecycle assertions to migrate |
| --- | --- | --- | --- |
| `TestOfficialSDKRealCommand/unary and native identity` | R | Native model, ID, creation time, `hello`, usage 5 | Model, `store:false` |
| `warning extension through official SDK` | R | Unary `grafana` extra field parses and contains the `seed` warning; streamed extra field survives and stream closes cleanly | Keep SDK raw-field observation rather than relying on accumulation |
| `raw semantic defaults across modes` (raw HTTP and SDK rejection) | R | Unary/streamed success, streamed raw `[DONE]`, explicit storage refusal with typed 400 | Omitted/null/false storage and strict variants map to the tested defaults; `store:true` adds no attempt |
| `tools strict default and continuation` | R | One tool, `tool_calls`, tool-result continuation returns `hello` | Native strict defaults false; retain the existing continuation scenario and add explicit outbound call-ID observation at migration |
| `stream` (tools variant) | R | Accumulated choice, one tool, joined `{"city":"Rio"}`, usage 5, clean end | Preserve fragmented native response input and provider credential/path checking |
| `structured and reasoning` | R | Structured JSON and successful reasoning request | Native `text.format.strict` and `reasoning.effort:"high"` |
| `structured strictness and invalid output` | R | Valid JSON for strict variants; invalid data yields typed 502 unary and SDK stream error | Preserve `answer` format name and omitted/false/true strictness |
| `stream remains incremental and cancellation reaches backend` | R | First `hello` while upstream stays open, then client abort | Native disconnect signal and exactly one attempt |
| `auth resolution route and safe failure` | R | Typed 401, typed 404, undeclared/wrong-method route errors, safe 503 | Invalid token adds zero attempts; private upstream text absent from route/SDK errors |
| `TestOfficialSDK_HeterogeneousFallback` | R → C | Unary native ID/model/tool; streamed ID, creation time and accumulated tool | Four ordered requests across unary and stream; `store:false`, `parallel_tool_calls:false`, no camel-case duplicate |
| `TestOfficialSDK_CloudAccess` | R | Cloud namespace service account rejected; platform-minted internal service token succeeds with `hello` | Zero rejected requests, one successful request, distinct inbound credential role |
| `TestOfficialSDK_AnthropicFallback` | R → A | Unary native ID/model/usage, text or tool; tool continuation; streamed native ID, assembled text/args and usage, clean close | Ten requests in order; Responses storage disabled, Anthropic disable-parallel mapping, native path and key |
| `TestOfficialSDK_HostDeadline` | R | Host deadline errors before the longer SDK deadline and within the tested bound | One attempt, native cancellation observed |
| `startCommandWithOptions` / `TestMain` | Per case | Bounded readiness/clean exit | No fake backend key in stderr, no race reports, owned build/process/temp cleanup |

## Node command assertions still owned by legacy

| `command.test.ts` assertion group | Backend | SDK / inbound assertions to migrate | Native / lifecycle assertions to migrate |
| --- | --- | --- | --- |
| Plain unary `unary` | R, C, A | Per-backend ID/model, text, total usage, absence of native key in result | Native route/key; `store:false` for R/C |
| `warned` and `warningStream` | A | Unsupported `seed` warning, stream raw extension, model/ID on chunks | Same native route/key assertions |
| `mixed` loop (both modes) | R → R/C/A | `tool_calls` terminal in both modes, fallback identity in stream | Two attempts per mode; primary storage/parallel flags false, correct fallback mapping and no camel-case alias |
| `partial`, `partialStream` and unary `empty` | C | Partial tool arguments remain partial on `length`; empty text is successful `stop` | Distinct synthetic partial and empty responses |
| `called` / `continued` | R, C, A | `tool_calls`, `call_weather`, continuation produces `hello` | Preserve role-specific continuation payloads; assert matching native tool ID when migrated |
| `withTools` stream loop | R, C, A | One finish, usage 5, parsed assembled arguments or plain text (R/plain overlaps above) | Native route/key and R/C store assertions |
| `n:2` rejection | R, C, A | Typed 400 | No incremental request count |
| `emptyArgumentsNext` | A | Exactly one `{}` argument fragment; one `tool_calls` finish | Empty native tool input |
| `failNext` / fallback | A → A | Fallback native alias/model and text; tool fallback completes | Two attempts on pre-output 503 |
| `completion` / `parsed` | R, C | JSON schema output and Zod SDK helper projection | Same route/key/storage assertions |
| `holdNext` / cancellation / recovery | R, C | First text visible while held, abort; subsequent completion works | Native cancellation and exactly one attempt before recovery |
| `truncateNext` | A → A | SDK rejects after visible `hello` | One attempt; no replay/fallback after output |
| Shared host lifecycle | R, C, A | Ready host, clean bounded process exit | No race reports, closed replay connections and temporary artifacts removed |

## Stored catalog assertions still owned by legacy

| `catalog_test.go` assertion group (Go / R) | SDK / inbound assertions to migrate | Native / lifecycle assertions to migrate |
| --- | --- | --- |
| `TestOfficialSDK_StackCatalog/{self-hosted,cloud}` → `saveSDKCatalog` | Catalog creation returns 201 and stored route invokes by alias | Distinct secure key; test-only native endpoint proxy/CA |
| Catalog unary | One choice, `hello`, `gpt-4o`, no catalog key in raw JSON | Exactly one catalog hit, model `gpt-4o`, store disabled |
| Catalog streaming | Native model and key redaction on chunks, full text, exactly one `stop`, one usage-only chunk with total 5, clean end | Two accumulated catalog hits, native model and stream flag; zero operator hits |
| Namespace route after catalog request | Cloud rejects with typed 400; self-hosted resolves `gpt-4.1` | Catalog count unchanged in both modes; operator zero in cloud, one in self-hosted |
| Catalog host lifecycle | Bounded/clean process with race-instrumented test build | Cleanup of proxy, CA and plugin resources; retain independent operator and catalog capture |

For each migrated group, add the exact replacement row and assertion, client,
backend, host and same-candidate verification result. Keep the legacy task
required until every entry is reconciled, including the raw checks and assertions
inside the synthetic backend handlers.
