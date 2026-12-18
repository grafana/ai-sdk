# Align Claude Opus 5.5, Fable 5.1 and Fable 5.2 requests

## Why

Anthropic Messages and Bedrock Converse currently classify these models partly through broader family defaults. That can send thinking and tool choice combinations the models reject. Anthropic Messages also lacks the mapping from computer toolset members to one application-defined tool.

## What Changes

- Apply the model-specific thinking, sampling, tool-choice and structured-output rules on each transport, including regional Bedrock IDs.
- Support `anthropic.computer_toolset_20260801` through the existing provider tool representation on Anthropic Messages. Validate member calls, preserve provider metadata, and replay tool calls and results in the native format.
- Do not add the Anthropic Messages computer toolset to the Converse tool catalog.

## Capabilities

### New Capabilities

### Modified Capabilities

- `model-capabilities`: Model-specific thinking and tool choice rules for Opus 5.5 and Fable 5.1/5.2.
- `bedrock-provider`: Converse thinking, choice and structured-output routing for those models.
- `anthropic-tool-options`: Computer toolset declaration, member validation, and continuation.

## Impact

The Anthropic and Bedrock provider modules change their request conversion; Anthropic also changes unary and streaming response conversion. No new module dependency or Gateway API is required.
