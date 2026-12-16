## Why

Applications need to cap concurrent local tool side effects or run dependent calls sequentially. Approval responses can arrive in a different order from the model's calls, making sequential execution unreliable unless the original order is restored.

## What Changes

- Add an optional per-generation local tool execution limit. Omission remains unlimited.
- Schedule fresh and resumed approved tool calls in model-call order, without starting queued calls after cancellation.
- Keep live tool events in completion order and keep recorded local results in call order.

## Capabilities

### Modified Capabilities

- `concurrent-tool-execution`: configuration, scheduling, cancellation and event order.

## Impact

StreamText, GenerateText, and ToolLoopAgent share the setting. Provider-executed tools and provider request options are unaffected. Tool deadlines, approval replay policy, and tool declaration and repair are out of scope.
