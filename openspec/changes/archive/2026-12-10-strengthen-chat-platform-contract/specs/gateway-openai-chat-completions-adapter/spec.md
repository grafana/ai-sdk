## MODIFIED Requirements

### Requirement: Official Chat clients through the plugin protocol

Official OpenAI Go and TypeScript clients SHALL exercise the built plugin via
the test-only platform host using delegated test identities and synthetic
native providers. Evidence SHALL cover unary/streaming, tools/structured
output, native diagnostics, fallback and cancellation, and SHALL distinguish
mapping/protocol-hop proof from live-provider or deployed-Grafana acceptance.

#### Scenario: Go and TypeScript SDK consumption
- **WHEN** the exact pinned clients invoke the represented Chat subset through
  the protocol test host
- **THEN** they consume unary responses and streamed chunks and the native
  providers receive backend-specific per-attempt Chat translations.

#### Scenario: Incrementality and cancellation
- **WHEN** the synthetic provider delays between text fragments or blocks
  until the caller cancels
- **THEN** the client sees incremental output and cancellation reaches the
  provider through the shared runtime and plugin host.
- **AND** the TypeScript held-stream test SHALL show that the native connection
  is open and unterminated before caller abort and disconnects before native
  completion or test teardown. Normal completion SHALL NOT count as cancellation.

#### Scenario: Authenticated namespace routing
- **WHEN** a caller authenticated by the test host probes the namespace
  Chat Completions path with an undeclared method, requests the undeclared
  namespace model-listing path, or submits an invalid Chat Completions POST
- **THEN** the test SHALL distinguish method rejection, the missing route,
  and Chat request validation by status and body, with no native provider
  invocation. An unauthenticated rejection SHALL NOT count as routing evidence.

#### Scenario: Official SDK calls catalog in both Gateway modes
- **WHEN** an official OpenAI client uses a delegated service-account identity
  to call a saved catalog through the built plugin in self-hosted and cloud
  access modes
- **THEN** unary and streamed completions succeed and the synthetic native
  provider receives the catalog model and key, not the operator's. The test
  does not attest to secure value availability in a deployed Grafana Cloud.
