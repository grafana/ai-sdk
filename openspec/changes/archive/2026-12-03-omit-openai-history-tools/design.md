## Context

Reference: `@ai-sdk/openai@4.0.125`, Vercel commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`, `openai-responses-prepare-tools.ts` and its omission tests. This is provider implementation request parity; synthetic HTTP captures are the appropriate evidence, with no recorded fixture changes.

## Goals / Non-Goals

Keep the function active in core orchestration while suppressing only its request definition. Additional-tool history emission belongs to #447.

## Decisions

Use an optional-behavior boolean with false as the existing behavior. Apply omission before namespace/schema request conversion. Retain the original tool list for output-schema detection and execution. Reuse the allowed-tools exclusion warning and return a contextual Go error for unsupported forced choices. Preserve an explicit empty JSON array when omission removes all functions. Existing namespace resolution is unchanged (#630 owns broader precedence).

## Risks / Trade-offs

History must actually contain the omitted definition; this option cannot prove provider knowledge. Synthetic tests establish serialization and local execution, not live-provider acceptance. The opt-in API requires no migration.
