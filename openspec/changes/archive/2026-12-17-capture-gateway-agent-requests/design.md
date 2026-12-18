## Capture

Run an official, digest-verified CLI on Linux arm64 with a clean temporary home
and one harmless local read. The container is non-root, read-only, has no
network aside from its own loopback, and runs without capabilities. Pi's
official archive includes its runtime assets. Claude Code's binary is verified
against its signed manifest. Other archives are verified against pinned
digests published on their official releases.

The CLI authenticates only to the in-container listener with a disposable
credential. Bounded stdio frames carry HTTP exchanges to the brokered
forwarder. Only the forwarder uses the provider key. Fixed destination and
route allowlists, model allowlists, byte and request caps, bounded time,
no redirects, and private-by-default provider settings constrain egress.
The recorder does not inject a token limit where the CLI did not send one.
It screens memory-only HTTP evidence before publishing an entire bundle.

Native references are Anthropic Messages, OpenAI Chat Completions, and
OpenAI Responses. OpenRouter Chat evidence is captured separately with its
own broker alias and no model-routing override. Capture side traffic that
actually occurs; do not generate a request a pinned client did not make.

## Replay

Send captured request bytes to a real local ModelCatalog route. Serve the
recorded native response bytes from the appropriate offline backend.
Use the native-provider proxy for OpenAI Responses and the
`openai-compatible` backend for Chat. Check request admission, native request
shape, terminal/client-visible content, and replay integrity independently.
The agent replay compares complete streams; existing SDK rows own incremental
delivery proof.

A named expected failure records an exact difference set plus owning issues.
An unexpected pass, changed difference, failed setup, or replay-integrity
error fails the regression check. The compatibility preview still reports
only official SDK witnesses, not the agent HTTP differential.
