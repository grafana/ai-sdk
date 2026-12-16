## Why

A live Claude Code canary needs controls and an evidence contract before an operator can approve live access. A dry-run or a synthetic continuation must not count as a compatibility result.

## What Changes

- Add a manual, credential-free check of one proposed catalog Messages canary profile.
- Define bounded execution, credential roles, and evidence requirements. Add an offline oracle for a causal read/edit loop in a disposable workspace.
- Keep live evidence out of the recorded compatibility preview and required CI gates.

## Capabilities

### Modified Capabilities

- `conformance-testing`: define live-canary preparation and future evidence admission.

## Impact

Conformance tooling and documentation only. No installed or distributed Claude binary, provider request, credentials, scheduler, live launcher, or publication path.
