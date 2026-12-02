## Why

User-approval policies lose their explanation before it reaches clients. Issue #904 requires the request reason available in ai@7.0.183 to survive stream, UI and response-message projection.

## What Changes

- Add the request reason to ToolApprovalRequest and propagate it through user-approval requests and response content.
- Preserve the reason through schema-parsed frontend assembly and history conversion.
- Verify signatures remain independent of the request reason and automatic decision reasons stay on responses.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `tool-approval-orchestration`: Preserve policy request explanations through public projections.

## Impact

Root SDK approval and projection code, provider-independent UI snapshots and cross-language integration tests. No dependency or provider protocol changes.

## Non-goals

Automatic-denial signing, approval response deduplication, provider-originated reasons and redesign of existing optional-string policy inputs.
