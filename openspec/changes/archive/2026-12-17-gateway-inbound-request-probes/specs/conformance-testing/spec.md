## ADDED Requirements

### Requirement: Recorded inbound request compatibility probes

Mounted Chat Completions and Messages replay SHALL check requests that reuse official SDK history and exercise the native request contract independently of full response comparison.

#### Scenario: A recorded continuation reuses SDK history

- **WHEN** a recorded case makes multiple exchanges through a pinned official SDK
- **THEN** each follow-up is independently tried using the SDK's returned Chat assistant messages or Messages content blocks, without projecting away their fields
- **AND** the verification checks the outbound native request while preserving fixture-owned tool results
- **AND** a named compatibility defect must reproduce exactly, without accepting an unexpected pass or a different failure

#### Scenario: A request exercises a documented native field

- **WHEN** a request-only probe sends a stable setting or representative history field from the pinned API request contract
- **THEN** the harness checks the field's native mapping, documented omission, or documented rejection before provider execution
- **AND** a rejected probe cannot pass if it reaches the backend
- **AND** recorded response inputs and acquisition expectations remain unchanged
