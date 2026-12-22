# Align Claude Opus 5.6 and Sonnet 5.6 capabilities

## Why

Anthropic Messages and Bedrock Converse currently match `claude-opus-5-6` and `claude-sonnet-5-6` through the generic Claude 5 family rules. That sends `thinking: {type: "disabled"}` and forced `tool_choice` (`any`/`tool`), which both models reject with a 400 per their migration guides, and in Bedrock omits `strict` tool and native structured-output support.

## What Changes

- Classify `claude-opus-5-6` and `claude-sonnet-5-6` alongside `claude-opus-5-5` in Anthropic Messages (`rejectsThinkingDisabled`, `rejectsForcedToolUse`, without `between_tools`).
- Match Claude Opus 5.6 and Sonnet 5.6 in Bedrock Converse `adaptiveOnlyClaudeModelPattern` and `strictToolClaudeModelPatterns`.
- Document Opus 5.6 and Sonnet 5.6 alongside Opus 5.5 in `docs/providers/anthropic.md`.
- Correct the adaptive-thinking and forced-tool-use model lists in `docs/providers/bedrock.md`.

## Capabilities

### New Capabilities

### Modified Capabilities

- `model-capabilities`: Adaptive-only thinking and forced-tool-choice rules for Opus 5.6 and Sonnet 5.6.
- `bedrock-provider`: Converse adaptive-only thinking, forced-tool-choice, strict tool, and native structured-output routing for Opus 5.6 and Sonnet 5.6.

## Impact

The Anthropic and Bedrock provider modules update model capability classification. No public API, model list, or upstream baseline version changes.
