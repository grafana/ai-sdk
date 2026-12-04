## Why

OpenAI Responses repeats active function definitions even when the model learned them from history. Issue #633 requests the registered upstream opt-in omission behavior.

## What Changes

- Add `OpenAIToolOptions.OmitFromRequestTools` for function tools.
- Preserve local execution and output-schema handling, emit an empty tools array when all functions are omitted, and reject unsupported forced choices before HTTP.
- Exclude omitted functions from allowed-tools selections with the upstream warning.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: request omission for history-loaded function tools.

## Impact

OpenAI request preparation and its tests. No dependency or frontend wire changes. Additional-tool history emission remains #447 / PR #918.
