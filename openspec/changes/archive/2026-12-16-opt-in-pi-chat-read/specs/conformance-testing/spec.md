## ADDED Requirements

### Requirement: Explicit selection of the Gateway agent lane

The Gateway conformance runner SHALL include real-agent rows only when the agent lane or an exact agent row is explicitly selected. Agent row attribution and reconciliation SHALL distinguish a real task process from setup, prerequisite checks, and offline harness tests.

#### Scenario: Agent row is unavailable
- **WHEN** an agent row is selected without verified stock-client and confinement prerequisites
- **THEN** the runner reports the selected row as not executed, without a client invocation or any compatibility evidence, and exits nonzero

#### Scenario: No agent opt-in
- **WHEN** the runner is invoked without explicit agent selection
- **THEN** the SDK lane inventory does not change and no agent setup or execution occurs

### Requirement: Pi catalog Chat read proof

A passing Pi 1.8.0 read row SHALL require a stock Pi task completing normally through the mounted catalog Chat Completions route using the configured `openai-completions` profile. The scripted native Chat backend SHALL accept the continuation only when it contains the original read call and a matching tool result with a fresh marker obtained from a disposable file.

#### Scenario: Read tool continuation
- **WHEN** the first streamed request advertises the read tool for the configured model
- **THEN** the scripted backend emits one read call for the disposable file
- **AND** the mounted and native observations establish exactly two requests and successful completion, with the original call ID and file marker on the native tool result
- **AND** neither the prompt nor any scripted model response discloses the marker

#### Scenario: Continuation with a wrong marker or call ID
- **WHEN** a continuation omits or changes the marker, changes the original call ID, or merely puts the marker in a prompt
- **THEN** the native checkpoint rejects the continuation without a successful terminal stream
- **AND** offline controls of the checkpoint never count as a Pi invocation

#### Scenario: Limited evidence
- **WHEN** an agent result is saved
- **THEN** it contains only sanitized workflow observations, not task bodies, tokens, or session history
- **AND** a result applies only to the pinned profile and scripted read workflow
