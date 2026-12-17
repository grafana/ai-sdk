## MODIFIED Requirements

### Requirement: Streaming native identity and diagnostics

The adapter SHALL flush its opening assistant-role chunk when native response metadata supplies an id, model or creation time. It SHALL use available identity and fill absent fields with unary fallbacks. Public id/model/created SHALL remain stable after opening. Later native identity SHALL appear in `grafana.native_response`; supported stream-start warnings SHALL appear in `grafana.warnings` without making otherwise valid output fail.

#### Scenario: Native identity arrives before content
- **WHEN** native response identity is available while the provider is still holding back text, tool progress or finish
- **THEN** the adapter flushes the assistant-role chunk with that identity and uses it for subsequent chunks.

#### Scenario: Early and late identity
- **WHEN** response metadata arrives before or after the adapter opens the stream
- **THEN** early metadata supplies public identity, while late metadata uses
  the extension without changing the identity of later chunks.
