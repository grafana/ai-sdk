## ADDED Requirements

### Requirement: User approval request reasons survive public projections

A user-approval policy's nonempty Reason SHALL be preserved verbatim on ToolApprovalRequest, StreamToolApprovalRequest, the tool-approval-request UI chunk, collected content and response-message approval parts in StreamText and GenerateText. Frontend assembly SHALL expose it as approval.requestReason, and conversion back to model history SHALL preserve it as reason. The reason SHALL NOT participate in approval signing. Automatic approved and denied decisions SHALL keep their reason on the response rather than the request.

The existing Go policy string treats an absent and explicitly empty reason as the same zero value and SHALL omit both. This is an existing representation boundary relative to upstream's optional string, which can retain a supplied empty string; this change does not redesign policy inputs.

#### Scenario: A policy explains why review is needed
- **WHEN** a policy returns user-approval with Reason `over budget`
- **THEN** all request projections SHALL contain `over budget`
- **AND** the tool SHALL remain pending without executing

#### Scenario: No request explanation
- **WHEN** a user-approval policy has a zero-value Reason
- **THEN** serialized request projections SHALL omit reason

#### Scenario: Request reason does not alter signatures
- **WHEN** the same signed call and approval identifiers are used with different request reasons
- **THEN** the signatures SHALL be equal and remain valid

#### Scenario: Automatic decision reasons stay on responses
- **WHEN** a policy automatically approves or denies with a reason
- **THEN** the approval request SHALL omit reason
- **AND** the approval response SHALL preserve that reason
