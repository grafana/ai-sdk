## ADDED Requirements

### Requirement: Azure reads cache breakpoints under openai

For an Azure-identified model, the provider SHALL read `promptCacheBreakpoint` from `azure` and, when it is absent there, from `openai`. Other identities SHALL NOT read `azure` breakpoints.

#### Scenario: Breakpoint under openai on Azure

- **WHEN** a part sets a breakpoint under `openai` and other options under `azure`
- **THEN** the request SHALL include the breakpoint
