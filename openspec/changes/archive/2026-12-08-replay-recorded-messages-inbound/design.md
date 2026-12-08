## Evidence boundaries

The recorded Anthropic config declares whether a fixture fits the native text
and client-tool profile. Discovery does not read generated expectations.
Every admitted fixture must have one request snapshot for every immutable
response. The direct SDK invokes only native loopback replay. The mounted SDK
uses the catalog alias on the platform test host. Both use the same generic
exchange code, but record SDK launches separately from native observations.

When the SDK produces tool calls, the next fixture snapshot identifies the
recorded result values. The next actual request includes the SDK's assembled
assistant content and uses the SDK-observed IDs for those results. Missing,
additional or mismatched tool names, ordered blocks, arguments and results
fail; preassembled assistant history is not replayed as SDK output.

The mounted native request retains options such as function strictness.
Compare tool-result text in its string or single-text-block representation.
The direct tool caller marker does not change client-executed tool semantics.
Verify API version, beta flags and the backend API-key role at the native
Gateway boundary against the registered request snapshot. Store the official
client's observed direct headers separately, with its bearer token redacted.
Compare assembled SDK content and ordered block/terminal lifecycle, not how
the text or JSON is divided into individual deltas.

The Vercel provider baseline is separate from the official vendor SDK pins.
The indexed upstream unary import is not a recording and is not enrolled.
No live unary capture or provider credentials are used.
