# Design

## Context

See proposal.md for motivation. The registered baseline after reconciling main is Vercel commit `ed1948c4d7161029bbf053f118646d92d0447b50`, Gateway 4.0.159 and provider-utils 5.0.86. The relevant Gateway implementation/tests and provider-utils event parser/response handler implementation/tests are byte-identical to the original comparison at `71aa4dd03a840c9a98bc7426402a96fb9fe147c2` (Gateway 4.0.157/provider-utils 5.0.85). `gateway-language-model.ts` calls `createEventSourceResponseHandler(z.any())`; `parse-json-event-stream.ts` applies the default 64 × 1024 × 1024 character backstop through eventsource-parser 3.1.1. Its tests cover near-limit JSON, incomplete lines, accumulated data and cancellation.

## Goals / Non-Goals

The parser must stop retaining an oversized event before appending the code unit that crosses the limit, independent of transport fragmentation. Existing SSE framing, raw filtering, cancellation and ownership remain intact. The server's own resource policy, other providers and PR #1014's shared framer are outside this packet.

## Decisions

- Count UTF-16 code units after UTF-8 decoding, as JavaScript string length does: BMP characters count once, supplementary characters twice. A byte bound would reject non-ASCII events earlier; a rune bound would admit supplementary characters later.
- Bound normalized event data, including LF separators between data lines, at exactly 64 × 1024 × 1024 units. Strip the `data:` prefix and its optional space from accounting. Also bound accumulated data plus the current non-data line, so an ignored unterminated line cannot grow memory indefinitely. Completed ignored lines release their budget.
- Check before appending, preserving the original bytes. Malformed UTF-8 bytes each consume one replacement-character unit for accounting; decoding behavior is unchanged. Track line and event counts incrementally, classify the prefix once per line, and append payload directly to one event buffer. Ignored lines are counted but never retained. ASCII uses ReadByte; only non-ASCII requires rune decoding. Capacity doubles only when necessary, capped at three UTF-8 bytes per allowed UTF-16 unit, avoiding excessive cumulative allocation at large sizes.
- Use a private test override for small exhaustive boundary cases; production always selects the fixed constant. Route only the size sentinel through `protocolError`; actual I/O failures remain retryable.
- This is a parity-preserving Go adaptation of the fixed event backstop. eventsource-parser checks pending line/data buffers after a transport chunk, and can dispatch a complete event before checking. Go deliberately makes the issue's event-bound contract deterministic, excluding field syntax from data accounting, rather than reproducing that chunk-dependent admission behavior. No new knownGaps entry or baseline upgrade.

## Risks / Trade-offs

- UTF-16 counting does not imply a 64 MiB allocation cap: UTF-8 storage, slice growth and decoded JSON add bounded overhead. Documentation uses units precisely.
- Parser throughput could regress with rune accounting. Focused large-event tests and existing cumulative-stream tests cover the high-volume path; ASCII remains cheap.
- #1014 touches the same parser. Its PR explicitly defers runtime event-size policy; whichever lands second must preserve these boundary tests and policy.

## Migration Plan

No configuration or API migration. Oversized events now terminate; callers retain their HTTP/client deadlines. Reverting restores unbounded per-event buffering. Synthetic tests establish local behavior, not live provider acceptance; recorded conformance inputs stay unchanged.

## Evidence classification

This changes the existing provider-implementation/Gateway-client surface. The coverage map remains mixed with focused synthetic provider tests and frontend integration; its status and evidence location are unchanged. The new tests do not claim live-provider acceptance or recording provenance.
