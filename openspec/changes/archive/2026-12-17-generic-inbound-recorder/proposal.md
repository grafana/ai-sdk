## Why

A new inbound case currently needs custom acquisition code and cannot express the native requests coding clients use. One recorder should capture the native traffic and official SDK observation without turning Gateway output into expected results.

## What Changes

- Replace the Chat and Messages acquisition commands with a case-driven recorder for Chat Completions, Messages and Responses, in direct or mounted Gateway mode.
- Require one bounded run approval and screen the capture before publishing the original response bytes and allowlisted native request and HTTP evidence.
- Keep existing inbound replay and L1 provider recording unchanged. No new live recordings or CI jobs in this change.

## Capabilities

### Modified Capabilities

- `conformance-testing`: Generic native capture and unchanged reference replay for existing fixtures.
