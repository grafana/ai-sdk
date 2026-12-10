## Why

The OpenAI adapter drops tools selected by ordinary function result history, so a subsequent request cannot replay the insertion points of tools discovered during a conversation.

## What Changes

- Expose typed and raw result-part options for selecting registered functions, custom tools and namespace members.
- Emit the selected registered definitions after ordinary function outputs and grouped parallel wrapper outputs. Do not send history-supplied definition content.
- Reject malformed options before HTTP and warn when registered options differ or tools cannot be loaded.

## Non-goals

Do not change discovery matching, application tool execution, request-level tool omission, or system-message controls.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Replay registered additional tools from function result history.

## Impact

The OpenAI provider module gains an additive result option. Core forwarding and execution boundaries are verified, not changed.
