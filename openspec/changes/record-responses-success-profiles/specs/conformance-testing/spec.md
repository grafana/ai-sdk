## ADDED Requirements

### Requirement: Guarded successful Responses acquisition

The conformance tools SHALL offer three exact, opt-in direct OpenAI Responses
stream acquisitions for fixed public scenarios: text, one sequential function
call and result, and strict JSON Schema output. They SHALL use the pinned
official Node SDK, never retry, and never enroll as mounted or live CI rows.

#### Scenario: Admit only a fresh approved case

- **WHEN** preflight is run for one recognized selector with its fresh public configuration
- **THEN** it checks the request and SDK pin without credentials, network connections or evidence writes
- **AND** it does not imply transport reachability or permission to record

#### Scenario: Complete a bounded acquisition

- **WHEN** an authorized acquisition is invoked
- **THEN** it allows only TLS-verified POSTs to the official Responses endpoint, with `store: false`, a capped request and bounded SSE body, and at most 64 output tokens per request
- **AND** it allows one request for text or strict schema and at most two for the function case
- **AND** the second request uses the first official SDK response's validated call ID, matching function history and deterministic local result without server-side response state
- **AND** it screens native bytes and assembled outputs before SDK relay, requests before egress, and evidence before publication
- **AND** a redirect, rejection, interruption or incomplete or invalid exchange leaves no published capture

### Requirement: Successful Responses reference evidence

Each successful Responses acquisition SHALL bind byte-exact native SSE,
sanitized native request snapshots, and independent SDK events, interim
snapshots and final observations to its public config and SDK pin by digest.

#### Scenario: Verify success rather than final text alone

- **WHEN** the tool validates a complete recording
- **THEN** it checks native lifecycle, ordered deltas and IDs, completed items, usage and the SDK observations against the native SSE
- **AND** it verifies the function arguments and result correlation or checks the output against the declared strict schema, comparing the independently validated JSON with the SDK's parsed value
- **AND** a valid final object does not compensate for missing incremental evidence

#### Scenario: Audit and replay offline

- **WHEN** an acquisition is audited or selected for offline replay
- **THEN** missing, partial, stale or mismatching evidence fails closed
- **AND** replay confirms every expected exchange and SDK observation against the unchanged inputs with only a loopback endpoint and synthetic loopback credential
- **AND** neither offline validation nor replay claims that a mounted Gateway route was exercised
