## Why

A single successful Messages text exchange cannot protect request shapes or
client-tool continuation across real provider responses.

## Change

Reuse the official inbound recorder and independent SDK replay for Messages
text, unary history, and streamed tool exchanges. Keep live provenance and
generated expectations separate, including when a declared case is incomplete.

## Capabilities

- Modified: `conformance-testing`.

## Non-goals

No runtime change, new credential mechanism, CI policy, or claims from
loopback tests or a config without a successful acquisition.
