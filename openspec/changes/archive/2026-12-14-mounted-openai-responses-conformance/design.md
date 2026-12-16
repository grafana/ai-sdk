## Context

Direct codec tests exercise the OpenAI provider adapter without public host authentication or configured plugin routing. The existing mounted route tests use a synthetic backend. Existing Responses JSONL fixtures are Vercel-adapter acquisitions; they contain native events, not raw HTTP/SSE or official-client acquisitions. See the [compatibility test plan](/articles/gateway-compatibility-test-plan) for the delivery sequence.

## Decisions

- Use the shared replay adapter to transport unchanged recorded event payloads to a direct SDK and separately to the Gateway's OpenAI backend. Capture expectations from current SDK instances at run time.
- The official Go Responses driver and native OpenAI adapter require authenticated HTTPS. Use a per-invocation loopback test certificate on the SDK-facing and native connections, explicitly scoped to this replay; retain the default host protocol and ordinary build for existing inbound rows.
- Assert the recorded native request contract with explicit Gateway translations, and separately check the endpoint, credentials and refusal before consumption. Drive the second tool turn from the SDK-observed call, not from a hardcoded ID.
- Use an explicit backend/row selector to opt into the new rows. Do not change the existing required suites or use a config-only row as evidence.

## Boundaries

The local platform test host proves the public request path and plugin composition but not packaged Grafana or its manifest-driven route registration. Fixtures and direct evidence cannot prove official live acquisition or any unobserved terminal states.
