# Writing a provider

Write a provider when an LLM service cannot be represented safely by an
existing provider or a small OpenAI-compatible request transform. A provider
adapts the vendor's messages, tools, results, errors, and stream events to the
common `provider.LanguageModel` contract.

This is extension work for SDK and platform authors. Application developers
should start with the [provider overview](overview.md).

## Implement both call paths

A model implements `provider.LanguageModel`, including streaming and
non-streaming calls plus provider/model identity. See the
[interface reference](https://pkg.go.dev/github.com/grafana/ai-sdk/provider#LanguageModel)
for the exact methods.

Keep the adapter focused on provider concerns:

- convert `provider.CallOptions` into the vendor request;
- map vendor output into `GenerateResult` or ordered `StreamPart` values;
- preserve usage, warnings, finish reason, response metadata, and provider
  metadata;
- translate provider failures into `provider.APICallError` with correct retry
  classification;
- honor context cancellation;
- report unsupported generic settings as warnings when the call can proceed.

Do not import the root `aisdk` package from a provider. The `provider` package is
the transport-independent leaf contract.

## Preserve stream behavior

Emit parts in the order required by the common protocol. A streaming result must
close its channel, preserve errors, and stop promptly when the context is
cancelled. Forward provider chunks as they arrive. Use an explicit simulated
streaming wrapper for providers that return complete responses.

Tools, reasoning, files, sources, provider-executed tools, and structured output
all have provider-level representations. Implement only features the vendor
actually supports and return warnings for portable settings that must be
dropped.

## Store provider JSON

If you save `provider` values, write the current JSON form. The Go `encoding/json`
methods still read the historical forms below; those are local compatibility
adapters, not alternatives for [ProviderWire V4](../concepts/gateway-glossary.md)
HTTP requests or [UI message streams](../concepts/wire-protocol.md). The old
tolerant Gateway transport remains retired.

### Read/write matrix

Examples show the changed fields, not complete requests or events. The Go
codec writes the **Current** shape; it does not write the **Legacy** shape.
`Keep` means keep the indicated read adapter, with no deprecation or release
change. The malformed column describes existing behavior, not a validation API.

| Go read boundary | Legacy read | Current read/write | Malformed input today | Decision |
| --- | --- | --- | --- | --- |
| `DataContent`, including file data inside prompts and unary content | `{"bytes":"AQID"}`, `{"base64":"AQID"}`, `{"url":"https://example.com/f"}` | Tagged `{"type":"data","data":"AQID"}` or `{"type":"url","url":"https://example.com/f"}`; prompt data also supports tagged `reference` and `text` | Conflicting arms, unknown tags and missing/null tagged members fail. `bytes` decodes base64; the `base64`/tagged `data` string is not checked here. Untagged `base64:""` selects no arm; tagged `data:""` selects empty data | Keep (A, B) |
| `Message`, system role | `{"role":"system","content":[{"type":"text","text":"Hi"}]}` | `{"role":"system","content":"Hi"}`; other roles keep arrays | Non-system strings and non-array objects fail; absent/null content gives nil, and the writer concatenates text parts, dropping non-text parts and part-level fields | Keep (A, B) |
| `ToolResultOutput`, prompt tool result | `{"type":"text","text":"ok"}`, `{"type":"json","json":null}`, `{"type":"content","content":[]}`; `error-text` and `error-json` use the matching split field | `{"type":"text","value":"ok"}` etc.; `execution-denied` keeps optional `reason` in both shapes | Unknown type or missing selected value fails; null text/content fails, null JSON is valid. In a hybrid object a valid `value` controls the selected arm, but bad split fields can still trigger a decode error | Keep (A, B) |
| `ToolResultContentValue`, within tool-result content | `{"type":"file-data","data":"AQID","mediaType":"image/png"}`, `{"type":"file-url","url":"https://example.com/f"}`, `{"type":"file-reference","providerReference":{"openai":"file-1"}}` (supply the media type for all three) | `{"type":"file","data":{"type":"data","data":"AQID"},"mediaType":"image/png"}`; URL uses tagged `url`, provider references use tagged `reference` | Missing/null legacy payload fails; only `file-data` checks media-type presence on legacy read. Canonical `file` requires tagged `data` and a media type. A legacy reference containing the reserved key `type` can decode but fails on canonical write | Keep (B, C) |
| `GenerateContentPart`, unary `tool-call` | `"input":{"q":1}` | `"input":"{\"q\":1}"`; exact inner text is retained. Prompt `ContentPart.Input` is a JSON value, not this adapter. `StreamPart.Input` is a string and rejects an object | The unary reader unwraps the string without validating its contents as tool arguments; missing/null outer input becomes nil | Keep (B) |
| `StreamPart`, `file` / `reasoning-file` | `"fileData":"AQID"` (including `""` for an empty payload) | `"data":{"type":"data","data":"AQID"}` or `"data":{"type":"url","url":"https://example.com/f"}` | A successfully decoded `data` wins. Failed `data` conversion can fall back to `fileData`; if neither decodes the part can have nil `Data` | Keep (A, B) |
| `StreamPart`, `response-metadata` | `"responseId":"r1"` | `"id":"r1"`; timestamp, if set, is written in UTC with milliseconds | Non-string IDs can fail base decoding; empty/absent `id` falls back to `responseId` | Keep (B, D) |
| `StreamPart`, `tool-result` | `"output":{"type":"error-text","text":"boom"}` (the same prompt output union above) | `"result":"boom","isError":true`; text/JSON map to their value, content to an array, denial to a reason string plus `isError:true`; legacy JSON `null` maps to `result:null` locally | `result`, even `false` or explicit `null`, prevents fallback. A failed `output` decode can leave `Result` unset; failed re-encoding of legacy content can yield `null` | Keep (B) |
| `StreamPart`, `source` | `"source":{"sourceType":"url","id":"s1","url":"https://example.com/f"}` | Flat `"sourceType":"url","id":"s1","url":"https://example.com/f"` | A non-null nested source wins; a wrong-type nested source can fail base decoding. Failed flat-field interpretation can leave `Source` unset | Keep (B) |
| `StreamPart`, `error` | `"apiCallError":{"message":"boom","statusCode":500,"isRetryable":true}` | `"error":{"message":"boom","statusCode":500,"isRetryable":true}` | A non-nil typed `apiCallError` wins; a wrong-type legacy field can fail base decoding. The current `error` arm also accepts arbitrary detail and can convert it to message text | Keep (A, B) |

Other inputs that happen to decode are not supported legacy formats. For
example, untagged `text` and `reference` fields can enter the `DataContent`
fallback, and decoding a `bytes` or `fileData` byte slice can also accept a
JSON array of numbers. Neither is a historical write form covered here. Go
stream conversion fallback is not a promise that every malformed event is
accepted, or that successful unmarshal means no data was lost. Even valid legacy
stream tool results lose the nested output discriminator and output-level
`providerOptions`; denial with no reason and denial with an empty reason both
become `result:""` with `isError:true`. The stream result writer omits
`providerExecuted`. A legacy error object with neither a message nor a nonzero
status may be written successfully but then read as message text, losing its
structured fields.

### Evidence and release impact

- **A — historical writer:** the [original Go JSON design](../../openspec/changes/archive/2026-04-30-lossless-provider-wire/design.md)
  records system arrays, stream `fileData`, and `apiCallError`. The old writer
  could omit empty `fileData`; accepting the empty string is a read behavior.
  The [July read-compatibility spec](../../openspec/changes/archive/2026-07-07-provider-wire-upstream-decode-compat/specs/provider-wire/spec.md)
  records untagged bytes/base64/URL and split tool-result output as old Go writes.
- **B — compatibility intent and executable evidence:** the [canonical writer transition](../../openspec/changes/archive/2026-07-07-provider-wire-upstream-full-compat/design.md)
  records the prior Go writers and the switch to V4-shaped JSON. The [Go decode tests](../../provider/upstream_decode_compat_test.go)
  and [stream/unary tests](../../provider/upstream_encode_compat_test.go)
  prove local decoded values and current output independently of old binaries.
- **C — flat tool-result file forms:** the [tool-result alignment spec](../../openspec/specs/v4-tool-result-alignment/spec.md)
  already preserves these reads. Some conformance configs still use `file-data`
  as a fixture directive; the [test builder](../../test/conformance/runner.go)
  makes a Go value from it, not a production legacy JSON writer or reader.
- **D — response ID:** the `StreamPart` decoder explicitly falls back to
  `responseId`. The retention decision rests on that reader and its test;
  the historical writer transition does not establish when this alias shipped.

No current production writer was identified for these legacy forms **at these
positions**. Optional [structured logging](../../middleware/logger/logger.go)
uses the Go codecs for prompt messages and generated content before projecting
log attributes. [Buffered fallback](../../fallback/buffered_stream.go) marshals
stream parts for size accounting, not for storage.
[Agent Observability](../../middleware/agentobservability/map_request.go) and
[OpenAI-compatible request conversion](../../providers/openai-compatible/convert_request.go)
use the current tool-result content encoder in their own projections. Provider JSON writes in
[provider-part conformance](../../test/conformance/provider_parts.go)
exercise current shapes; replay compares those expectations as generic JSON,
not as stored legacy `StreamPart` values. Gateway HTTP has its own
[server DTOs](../../ai-gateway/providerwire/v4/request.go) and
[Go client codecs](../../providers/grafana/stream.go). In-repository evidence
establishes the old formats, not how many deployed applications or archives
still depend on them. No external persisted consumer was verified; that is not
evidence of disuse.

The reference is [the registered baseline](../../test/conformance/upstream.yaml),
`ai@7.0.183` / `@ai-sdk/provider@4.0.39` at `0411a13d`. The pinned
[prompt types](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/provider/src/language-model/v4/language-model-v4-prompt.ts),
[file types](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/provider/src/language-model/v4/language-model-v4-file.ts),
[generated tool calls](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/provider/src/language-model/v4/language-model-v4-tool-call.ts),
and [stream parts](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/provider/src/language-model/v4/language-model-v4-stream-part.ts)
are the shape reference, not a schema for stored Go JSON. V4 allows `URL`
and `Uint8Array` in memory; Go stores URL text and base64 in JSON. V4 defines
stream tool `result` as non-null and `error` as `unknown`; the Go codec can
store a null result and projects its own error-object structure. For local
unary files, Go shares `DataContent` with prompts; V4 generated files allow
only the tagged data and URL arms.

There is no required migration or version bump. If you choose to rewrite your
stored data, back it up, decode with the corresponding Go type, check the
expected value and required fields (especially files and tool results), then
marshal to a separate copy. Decode the new copy again and compare the fields
and presence that your application relies on before replacing the original.
Keep the original if the conversion loses information you need. If removal is proposed later, first identify affected
reader/writer versions and stored datasets, give consumers a tested conversion
and rollback path, and agree on a breaking release boundary. Encoder refactors
must preserve the matrix's canonical members, presence and tool-input text;
these refactors do not decide when reads can be removed.

## Package the provider separately

Provider integrations should be separate Go modules so vendor SDKs do not enter
the core dependency graph. Follow the existing `providers/<name>` modules for
constructor, option, test, and documentation conventions.

## Test the boundary

Test request conversion and response conversion independently. Include:

- representative message and tool requests;
- streaming event sequences;
- malformed and non-2xx errors;
- cancellation;
- provider-specific options;
- unsupported-setting warnings.

Then add conformance fixtures against the registered upstream package versions.
The baseline is recorded in `test/conformance/upstream.yaml`; do not compare
against upstream `main` silently. See the
[conformance test guide](../../test/conformance/README.md).

## Reference

- [`provider` package](https://pkg.go.dev/github.com/grafana/ai-sdk/provider)
- [How a request runs](../concepts/architecture.md)

---

← [OpenAI-compatible](openai-compatible.md) · [Docs index](../README.md) · [Production checklist →](../best-practices/production.md)
