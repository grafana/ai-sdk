## Why

Go callers cannot express several Anthropic request settings that the pinned upstream adapter already forwards. Reasoning history also needs an explicit opt-out so callers can replay a conversation without returning previous thinking to the model.

## What Changes

- Add typed and raw call options for global cache control, opaque user ID, inference speed, admission tier and inference geography.
- Add adaptive thinking updates and thinking block binding, including binding without a thinking mode.
- Allow reasoning replay to be disabled without modifying the prompt or disabling new thinking. Omit unsigned reasoning that Anthropic cannot authenticate.
- Leave context editing, inline system options, custom beta naming and constructors unchanged.

## Capabilities

### New Capabilities

- `anthropic-request-controls`: Request-level controls and thinking configuration for Anthropic Messages calls.

### Modified Capabilities

- `anthropic-prompt-conversion`: Replay only authenticated reasoning and allow callers to suppress that replay.

## Impact

The Anthropic adapter and its direct and Vertex request tests; no SDK dependency, response shape, or frontend protocol change.
