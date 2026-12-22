# Design

## Context

Upstream Vercel AI SDK `5d67eaa` (`@ai-sdk/anthropic` 4.0.127 and `@ai-sdk/amazon-bedrock` 5.0.170) classifies Claude Opus 5.6 and Sonnet 5.6 as adaptive-only models that reject disabled thinking, budget-based thinking, and forced tool use (and do not support `between_tools` thinking), while supporting `strict` tools and native structured output on Bedrock.

## Goals / Non-Goals

- Reuse existing Anthropic Messages and Bedrock Converse request routing for adaptive-only models.
- Keep `ModelIDs()`, `vertexModelMap`, Bedrock model lists, and `upstream.yaml` (pinned at 4.0.120) unchanged.

## Decisions

- Add `claude-opus-5-6` and `claude-sonnet-5-6` to the `claude-opus-5-5` case in `providers/anthropic/models.go` (not `claude-sonnet-5-5`, since Sonnet 5.6 rejects `between_tools`).
- Extend `adaptiveOnlyClaudeModelPattern` and `strictToolClaudeModelPatterns` in `providers/bedrock/model_family.go` to match Opus 5.6 and Sonnet 5.6.

## Risks / Trade-offs

- `upstream.yaml` remains pinned at `@ai-sdk/anthropic` 4.0.120, which predates Claude 5.6, so no upstream fixture is added in this change; request behavior is verified with focused unit tests in both provider modules.
