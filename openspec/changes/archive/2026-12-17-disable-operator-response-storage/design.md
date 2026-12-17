## Decision

Use the verified account access decision at request selection to reject the explicit configured ProviderWire opt-in, and apply one candidate-local storage policy after adapter translation and before OpenAI request conversion. Cover both operator OpenAI and Bedrock Mantle; their Responses APIs enable response storage by default. Setting the typed option before conversion also selects stateless history handling. Do not alter caller options or treat a saved stack catalog as an operator catalog.

The inbound Responses adapter explicitly requires false for stateless continuation: a client that assumes storage may replay items by reference, which the adapter does not support. Chat Completions already rejects true regardless of credentials and continues to send false for accepted calls. Messages has no storage field. The compatibility adapters do not gain a way to supply request-scoped account credentials.

## Conformance

ProviderWire rows through operator-configured OpenAI or Mantle use the named `gateway-operator-responses` request expectation. Replay the untouched fixture through the pinned reference provider with storage off. Apply the resulting inline input, explicit false, and encrypted-reasoning include to the expected request only, prepending the include in the Go adapter's stable request order. Keep comparison exact for captured requests and every other field; do not change the direct goldens or the requests made by the Gateway clients.

## Upstream reference

At `@ai-sdk/openai@4.0.134` (vercel/ai `2c6308e7`), the direct Responses adapter uses the caller's store option and ordinarily omits the field when unset. It assumes storage when converting history in that case. The Gateway restriction is intentionally narrower than the direct SDK contract; the public Go providers retain their defaults. [Bedrock Mantle documents the same storage-enabled default](https://docs.aws.amazon.com/bedrock/latest/userguide/bedrock-mantle.html#bedrock-mantle-responses-state).
