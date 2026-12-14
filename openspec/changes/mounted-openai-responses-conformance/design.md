## Context

Direct codec tests bypass the public manifest, host authentication and native provider adapter. Existing Responses JSONL fixtures are Vercel-adapter acquisitions; they contain native events, not raw HTTP/SSE or official-client acquisitions. See the [compatibility test plan](/articles/gateway-compatibility-test-plan) for the delivery sequence.

## Decisions

- Use the shared replay adapter to transport unchanged recorded event payloads to a direct SDK and separately to the Gateway's OpenAI backend. Capture expectations from current SDK instances at run time.
- Assert the recorded native request contract with explicit Gateway translations, and separately check the endpoint, credentials and refusal before consumption. Drive the second tool turn from the SDK-observed call, not from a hardcoded ID.
- Use an explicit backend/row selector to opt into the new rows. Do not change the existing required suites or use a config-only row as evidence.

## Boundaries

The local platform test host proves the public request path and plugin composition but not the packaged Grafana deployment. Fixtures and direct evidence cannot prove official live acquisition or any unobserved terminal states.
