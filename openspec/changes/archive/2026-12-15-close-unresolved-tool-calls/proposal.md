## Why

A step can end with a finish reason that withholds local tool execution, such as `length`, after the model has written a complete tool call. That call keeps no result: the step reports no output for it, and its response messages keep the bare call. A caller that continues the conversation then gets `MissingToolResultsError` before the next model call, so an agent loop stops. Each caller that continues must close such calls itself and match the prompt validation rules to do it.

## What Changes

- Add `CloseUnresolvedToolCalls`, an opt-in helper that gives each unresolved local tool call an error result with caller-supplied text, using the same resolution rules as prompt validation.
- Leave execution gating, response messages, multi-step continuation and prompt validation unchanged.

## Capabilities

### Modified Capabilities

- `tool-approval-orchestration`: a helper that closes tool calls that prompt validation would reject.

## Impact

Additive public API in the root module. Callers that do not use the helper see no change. Provider-executed calls and calls with tool approval requests are out of scope, as are automatic closing and changes to the finish-reason gate.
