## Mounted Messages validation

[Linux candidate job](https://github.com/grafana/ai-sdk/actions/runs/46950380516/job/143709936040)
with [sanitized evidence](https://github.com/grafana/ai-sdk/actions/runs/46950380516/artifacts/15642579109)
ran clean checkout `e92384467898415cac4cf6bbfa447cfb99edaf89`. The shared race
builder ran the candidate plugin on the platform test host. Anthropic Go
`v2.15.0` and Node `1.14.0` ran both client columns. Full inbound passed 18/18
on both cold (254.81 s) and reused (52.06 s) Go build caches, including all 16
Messages rows. The job's existing filtered rerun is a Chat row, not a second
Messages validation claim.

| Messages scenario | Native calls per row | Observed result in both SDKs |
| --- | ---: | --- |
| Unary text | 1 | Matched direct replay of `anthropic/upstream/unary-text-generation/input.response.json`: text, `end_turn`, input/output 12/29; mounted response reported the catalog ID. |
| Streamed text | 1 | Matched direct replay of `anthropic/recorded/simple-text/input.chunks.txt`: text, event indexes and order, one `message_stop`, `end_turn`, input/output 16/7. |
| API-key-only | 0 | Observed `x-api-key` without Authorization; test host refused with 401. No deployed Grafana status was tested. |
| Unsupported image | 0 | Bearer request refused with fixed 400 `invalid_request_error`. |
| Streamed tool continuation | 2 | Interleaved indexes and arguments, `tool_use` then `end_turn`; matching IDs and result payloads in the second request. |
| Error after content | 1 | Partial text and fixed `overloaded_error`; the same public SSE response through EOF had one error and no successful terminal. |
| Settings on Anthropic | 1 | Native effort and parallel flag applied; thinking and cache markers sent by the client but absent downstream. |
| Settings on Responses | 1 | Inverse parallel flag, `store:false` and token limit applied; inbound effort, thinking and cache markers not forwarded. |

The first candidate rejected both continuation rows at the native assertion:
its expected schema did not account for SDK serialization differences or the
registered provider's eager-input streaming default. The verified candidate
sends an identical explicit schema in both SDKs and asserts that native default.
No Gateway product behavior or provider fixture was changed.

On copies of each verified continuation artifact, changing only one tool
result ID in the second native request failed the correlation check. Appending
`message_stop` to each verified error trace also failed the same-exchange SSE
oracle. Frozen install, typecheck, scoped Go tests, the 12 focused runner,
replay and Messages tests, baseline validation, strict change validation and
docs lint passed locally. Strict validation of the synchronized spec reported
the same six pre-existing warnings as the parent. The local Darwin sandbox did
not run the race build; that setup error is not SDK evidence. No live provider,
Grafana image, or Claude Code was tested.
