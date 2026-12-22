# Proposal

## Why

When a failing finish, a local part-processing error, and another provider failure arrive in one stream, the visible error order and result failure need not match.

## What Changes

- Document which error wins when several types of failure occur in a step.
- Pin the existing precedence with deterministic tests. Production behavior is unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `stream-text-lifecycle`: Make provider and part-processing failure precedence explicit.

## Impact

StreamText lifecycle specification and tests only.
