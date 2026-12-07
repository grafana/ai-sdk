## Context

The registered Vercel baseline is git commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`. Its `@ai-sdk/google-vertex` source identifies itself as 5.0.149 and uses the supplied ID for both Vertex request actions. The upstream labels tests exercise both actions with an explicit suffix; structured-output tests use bare IDs. The Go provider already shares one Vertex resolver across both constructors and both inference methods.

## Decisions

Return the input whenever it has no curated mapping. Retain the curated aliases as an intentional Go deviation from TypeScript so historical direct Anthropic aliases still target their existing Vertex models. Do not derive a validity or availability check from the curated lists. Keep request path encoding and the Vertex body transformation in the existing transport.

There is no resolver mode: callers use the same effective ID through the helper and the Vertex constructors. A consumer comparing effective IDs must treat an unknown bare ID and its explicitly suffixed form as different targets.

## Migration Plan

If an old caller intended the previous implicit `@latest` target for an ID outside the map, supply that suffix explicitly. No migration is needed for known aliases, explicit versions, or direct Anthropic.

Test full encoded requests using fake auth and inference transports. This covers model routing, not live model availability or Google acceptance.
