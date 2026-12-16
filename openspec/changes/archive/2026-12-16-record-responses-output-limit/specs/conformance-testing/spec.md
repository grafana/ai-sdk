## ADDED Requirements

### Requirement: Direct output-limited Responses acquisition

The conformance tools SHALL offer a separately invoked `openai-responses`
acquisition for one fixed public text case. The pinned OpenAI Node SDK SHALL
initiate one streaming request on loopback. The recorder SHALL send the
corresponding HTTPS POST to `https://api.openai.com/v1/responses` for
`gpt-4.1-mini`, with `store: false` and `max_output_tokens: 16`. Neither hop
SHALL retry or follow redirects. The profile SHALL NOT enroll in the mounted
SDK matrix.

#### Scenario: Fresh and explicit acquisition

- **WHEN** the operator selects the exact profile and fresh case
- **THEN** preflight validates the request scope and installed pin without contacting the provider or attesting host transport readiness
- **AND** the SDK uses only a separate local bearer token on loopback, and the recorder sends the native credential only with the approved public request over the standard TLS-verifying HTTPS transport
- **AND** the recorder does not override inherited host egress policy and refuses ambiguous proxy or agent configuration
- **AND** a rejected, redirected, or incomplete HTTP exchange does not write evidence

#### Scenario: The model exhausts its output budget

- **WHEN** the complete native SSE ends with exactly one `response.incomplete` and `incomplete_details.reason` of `max_output_tokens`
- **THEN** native lifecycle, observed output, identities and usage agree with the independent SDK events, interim text and final response
- **AND** the recorder preserves byte-exact SSE, a redacted native request, the SDK observation and digests
- **AND** an event loss detected before the terminal overwrites text is not accepted as a successful observation

#### Scenario: Check the direct reference offline

- **WHEN** the acquired case is audited or checked by direct replay
- **THEN** stale pins, invalid evidence and content or digest mismatches fail validation
- **AND** explicit direct replay requires the fixture and confirms the native request and SDK observation without contacting the provider
- **AND** the inventory validates any acquisition present without treating absence as a recorded result
- **AND** successful direct replay is not evidence of a public Gateway route
