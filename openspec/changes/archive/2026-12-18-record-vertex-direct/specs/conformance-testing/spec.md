## MODIFIED Requirements

### Requirement: Generic inbound recording

One recorder SHALL accept native Chat Completions, Messages and Responses cases for a matching direct provider or a local Gateway and declared backend. L1 provider recording remains separate.

#### Scenario: Admit a bounded run

- **WHEN** an operator selects cases using the installed pinned tools
- **THEN** the recorder screens the declarations and requires one approval of cases, destinations, models, limits and estimated cost before provider I/O
- **AND** preflight and declined approvals send no requests; cases cannot supply credentials, arbitrary endpoints, provider-hosted tools or stored resources
- **AND** preflight prints a SHA-256 binding the exact screened plan, including request shapes, derived destinations, limits, tool revision, output destination and any local Gateway binary directory
- **AND** a live run requires the matching approved digest or explicit interactive confirmation; a mismatch fails before credential use or provider I/O
- **AND** Gateway recording can select the binary directory explicitly without relying on inherited environment, and runs private copies of the two binaries verified against the clean recording revision

#### Scenario: Capture and publish an approved run

- **WHEN** all approved exchanges, including any declared errors, complete and pass post-capture screening
- **THEN** a fresh bundle contains native request bodies, original response bodies, ordered allowlisted HTTP metadata, SDK observations, and tool and SDK versions
- **AND** later turns use SDK-observed assistant output, thinking signatures, replayable reasoning items and tool call IDs with case-declared local results
- **AND** a Chat follow-up may opt into the agent-shaped assistant history containing role, content and the observed tool calls
- **AND** credentials and Vertex OAuth exchanges are not written, and an incomplete or rejected run publishes nothing
- **AND** sensitive-content rejections report the stage, detector and safe field path without printing the rejected value
- **AND** transport diagnostics identify failure classes or codes without exposing URLs, raw headers or bodies; native HTTP mismatches report expected and observed status and recognized media, encoding and provider error values, omitting unrecognized or sensitive values
- **AND** Gateway observations alone are not independent replay expectations

#### Scenario: Direct Messages capture on Vertex

- **WHEN** a direct Messages case declares a Vertex model, project and location
- **THEN** the pinned official Anthropic Vertex SDK creates the native request for that destination
- **AND** service-account OAuth is limited to the approved token endpoint and is not recorded as a model exchange or logged
- **AND** capture metadata identifies the official Vertex SDK version
