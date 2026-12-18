## ADDED Requirements

### Requirement: Exact ignored cache annotation diagnostics
The Anthropic cache validator SHALL report upstream-compatible warning features and details for ignored annotations while preserving accepted request cache markers.

#### Scenario: Non-cacheable reasoning
- **WHEN** a thinking or redacted thinking block has a cache annotation
- **THEN** the warning feature SHALL be `cache_control on non-cacheable context`
- **AND** its details SHALL be `cache_control cannot be set on thinking block. It will be ignored.` or `cache_control cannot be set on redacted thinking block. It will be ignored.` respectively
- **AND** that annotation SHALL NOT consume a breakpoint

#### Scenario: Excess eligible annotations
- **WHEN** the fifth or later eligible annotation is encountered across tools, system messages, messages or tool results
- **THEN** its feature SHALL be `cacheControl breakpoint limit`
- **AND** its details SHALL be `Maximum 4 cache breakpoints exceeded (found N). This breakpoint will be ignored.` with N counting every eligible attempt
- **AND** only the first four eligible annotations SHALL remain in the request
