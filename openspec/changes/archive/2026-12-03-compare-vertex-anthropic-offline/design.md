## Context

The pinned Vertex Anthropic Node entry point adds a Bearer authorization header and configures the Anthropic adapter to use regional Vertex URL and body transformations. Go's exported `NewVertex` uses the native Anthropic SDK's Vertex middleware. Replacing either base URL would miss the behavior under test.

## Decisions

- Inject a Go HTTP transport after the native middleware and a TypeScript fetch implementation at the outbound boundary. Use a temporary ADC file and local fake token response in Go, and the public token generator override in TypeScript. Neither transport dials.
- Check each request against the same full JSON contract and exact escaped URL target. A synthetic, space-containing project name exercises escaping without implying live acceptance. Preserve absent fields, JSON array order, and stream-only flags; ignore only JSON object member order and whitespace.
- Reuse the existing Anthropic Messages JSON and event fixtures by path. Add SSE framing for replay. Compare parsed unary tool arguments (the SDKs format the string differently), ordered stream parts, finish, and full usage. Assert the extra Go response-metadata fields explicitly.
- Run the same request and result comparisons against corruptions at the in-memory boundary: direct-API target, unary action for streaming, missing tool delta, and missing final usage. Do not save these corruptions as fixture inputs.
- Execute the pinned TypeScript adapter at test time so baseline upgrades check it without regenerating a separate golden. Keep live Vertex authentication and acceptance separate.
