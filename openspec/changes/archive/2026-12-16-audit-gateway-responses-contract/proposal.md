## Why

The public Responses contract spans the Gateway router, the codec, and the SDK/native boundary. Recorded stream comparisons do not establish catalog policy, stateless refusals, or unary behavior. The codec also contradicts its own allowlist for `max_output_tokens`.

## What Changes

- Add a requirement-to-evidence inventory for both Responses capabilities.
- Strengthen the existing offline host tests with route selection, credential and tool isolation, fixed refusals, and zero native attempts. Compare a pinned unary fixture directly and through the mounted namespace route.
- Correct the codec scenario describing `max_output_tokens`. No runtime, recording, CI inventory, or supported-operation changes.

## Capabilities

### Modified Capabilities

- `gateway-openai-responses-route`: clarify host evidence for both public entry points.
- `gateway-openai-responses-codec`: specify the existing token-limit acceptance and refusal behavior.
