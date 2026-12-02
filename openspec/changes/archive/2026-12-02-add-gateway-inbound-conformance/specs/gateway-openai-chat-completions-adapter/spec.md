## ADDED Requirements

### Requirement: Row-level official Chat streaming evidence

The Gateway conformance harness SHALL check the same mounted Chat text-stream scenario with the pinned official OpenAI Go and Node SDKs. It SHALL assert the native request as well as SDK-visible completion and identify the host and synthetic evidence in the row report.

#### Scenario: Mounted Chat with a synthetic Responses backend

- **WHEN** either official SDK requests the namespaced Chat Completions text stream
- **THEN** the client consumes the expected assembled text and successful terminal state
- **AND** the harness observes the corresponding translated native request
