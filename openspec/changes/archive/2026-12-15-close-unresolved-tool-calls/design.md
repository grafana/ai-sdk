## Context

Pinned Vercel AI SDK `ai@7.1.4` runs local tools only when a model call finishes with `stop` or `tool-calls` (`isToolExecutionAllowedFinishReason` in `execute-tools-from-stream.ts` and `generate-text.ts`). Other outcomes record the stop as `model` (`stopped-by.ts`), and the step's response messages keep complete local calls without results. `convertToLanguageModelPrompt` then throws `MissingToolResultsError` for those calls if a caller sends the messages back. Go matches both rules (#208): `executeTools` applies the same gate and `sanitizePromptForProvider` the same validation. Upstream has no helper that closes these calls; callers must write their own.

## Decisions

- Keep upstream behavior by default. The helper is an opt-in Go extension with no upstream equivalent; it changes no stream part, UI chunk, provider request or response message unless a caller applies it.
- Resolve calls exactly as prompt validation does: a local call is resolved by a tool result before the next user or system message. A later result does not resolve it, so the helper closes it at its own position.
- Leave calls with a tool approval request to approval orchestration, so the helper never turns a pending approval into an error.
- Skip provider-executed calls, which need no client result.
- Place each new result in the tool message that directly follows the call's assistant message, or in a new tool message there, so providers that require results right after their calls accept the prompt.
- Take the result text from the caller, because only the caller knows why the call did not run and what the model should do next. Results use `ToolOutputErrorText`.
- Return a new slice and leave the input messages unmodified.

## Verification

Synthetic core tests cover placement, the user-message boundary, provider-executed and approval calls, and input immutability. An orchestration test streams a step that ends with `length` after one complete and one truncated call, observes `MissingToolResultsError` on continuation, and observes a successful model call after the helper. No provider fixtures, stream parts or UI chunks change, so no conformance fixture applies.
