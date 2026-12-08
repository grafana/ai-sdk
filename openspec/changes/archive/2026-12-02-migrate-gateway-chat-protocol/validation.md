## Mounted Chat protocol evidence

[Linux candidate job](https://github.com/grafana/ai-sdk/actions/runs/46952639818/job/143718209010)
and [sanitized evidence](https://github.com/grafana/ai-sdk/actions/runs/46952639818/artifacts/15643953106)
from clean checkout `21fcdb4e3ca7e44b577de53e551e94929c4098ee`.

| Invocation | Result | Wall time | Peak RSS |
| --- | --- | --- | --- |
| Full inbound lane, initially empty Go build cache | 32/32 passed and invoked | 328.65 s | 2,675,304 KiB |
| Exact Node/Responses continuation, reused cache | 1/1 passed and invoked; corrupt-ID witness rejected the changed request | 10.68 s | 2,228,232 KiB |
| Unchanged standalone contract, reused cache | Exit 0, same recorded candidate SHA | 60.88 s | 2,225,944 KiB |

The witness runs the row's SDK outcome and native assertions on the exact-row
capture, then changes only the observed outbound result ID. The SDK outcome
still passes and the native checker rejects the mismatch. The candidate's
independent required race job passed with no change to its legacy invocation.

The first full run found a harness expectation error: the compatible backend
in the legacy configuration does not opt in to native JSON Schema. The row
still checks the official client's JSON and Zod projection and now asserts
native `json_object` and the unsupported-schema warning on both client
responses. The Responses rows retain their native schema name and strictness
assertions. No Gateway behavior or test pin changed.

The host is the synthetic App Platform test host, not the Grafana image
stack. The proof covers the combinations and assertions in the
[Chat migration ledger](../../../../test/conformance/CHAT-MIGRATION.md). The
separate ProviderWire matrix still had 82 Bedrock provider-setup failures, not
a Chat migration result. Local Darwin race compilation was blocked by the
sandbox ahead of SDK invocation; mounted evidence is from Linux. Strict validation
passed for the change before archiving. The synchronized conformance spec
retains exactly the same six pre-existing length warnings under strict mode.
