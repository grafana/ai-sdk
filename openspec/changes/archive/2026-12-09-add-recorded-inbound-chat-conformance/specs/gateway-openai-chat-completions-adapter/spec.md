## ADDED Requirements

### Requirement: Recorded official Chat streaming evidence

The conformance harness SHALL compare mounted official OpenAI Go and Node
Chat clients against an independently generated direct official SDK
expectation from authentic matching-dialect provider input.

#### Scenario: Native Chat text and usage

- **WHEN** either SDK requests the recorded namespaced Chat text stream through the platform test host
- **THEN** the SDK observes the expected identity, assembled text, terminal reason and usage
- **AND** exactly one translated native request reaches replay with the expected method, route, backend credential and request body
