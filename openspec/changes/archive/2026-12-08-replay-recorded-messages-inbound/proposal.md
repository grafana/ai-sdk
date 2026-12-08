## Why

Exercise the mounted Messages adapter with pinned official SDKs using immutable
native recordings, rather than constructing provider events or SDK expectations
inside test scenarios.

## What changes

- Discover the recorded Anthropic text and client-tool profile and report
  excluded profiles explicitly.
- Generate the native reference offline with the official Anthropic Node SDK,
  then compare the mounted Go and Node SDKs against it.
- Continue numbered captures using the SDK's observed assistant calls and the
  corresponding fixture-owned result data.

## Capabilities

- Modified: `conformance-testing`, `gateway-anthropic-messages-adapter`.

## Non-goals

No runtime, authentication, CI policy, provider baseline or provider input changes.
A recorded success does not prove malformed requests, authentication refusal,
error termination, cancellation, backend translation or Claude Code behavior.
