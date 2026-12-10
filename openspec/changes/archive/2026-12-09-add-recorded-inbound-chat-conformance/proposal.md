## Why

ProviderWire parity does not establish that official clients can use a mounted
inbound API. A real provider capture and independent direct SDK replay make
that claim reviewable without live credentials.

## What Changes

Add a recorded Chat profile to the existing conformance commands and run
both pinned official SDKs through the mounted platform test host. Persist
authentic native input, a sanitized acquired request, acquisition provenance
and the observed SDK outcome separately from generated direct expectations.

## Capabilities

### Modified Capabilities

- `conformance-testing`: acquire, generate and compare independently.
- `gateway-openai-chat-completions-adapter`: mounted official-client evidence.

## Impact

Test infrastructure only. Retains required direct, ProviderWire and legacy
Chat checks. Unary, multi-turn, transport fault and cross-dialect coverage
are not established.
