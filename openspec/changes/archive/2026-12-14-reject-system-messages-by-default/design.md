# Design

## Context

Go converts UI history to provider messages, prepends configured instructions, then resolves any pending tool approvals. A step can replace its provider messages before model invocation. Once assembled, the provider prompt no longer identifies which system messages came from instructions.

## Goals / Non-Goals

- Distinguish conversation input and explicit step replacements from dedicated instructions without changing the provider prompt contract.
- Preserve order, text, and provider options when callers opt in.
- Do not change UI conversion, low-level provider calls, or native Gateway adapters.

## Decisions

- Validate initial model messages after conversation conversion and before prepending instructions or resolving approvals. Give `PrepareStep` a copy of the current message slice so replacing entries or roles in place cannot bypass validation. Validate explicit `PrepareStep.Messages` replacements before using them.
- Use a shared option with an explicit boolean, so Agent calls can inherit, enable, or explicitly disable a reusable setting. Retry the accepted provider prompt without reassembling it.
- Match the registered upstream `ai@7.1.1` rejection reason and default. Go reports it through its existing error lifecycle. Upstream StreamText revalidates step messages; upstream GenerateText only validates the initial prompt. Go intentionally applies the step check in both, since generation shares the streaming orchestrator and the option should not depend on delivery mode.
- Chat Completions and Anthropic Messages use the Gateway's provider-level execution runtime, not core orchestration. Their native system-message request handling remains unchanged.

## Risks / Trade-offs

- Go keeps its existing whole-prompt replacement semantics: `PrepareStepResult.Messages` wins over dedicated instructions, including `PrepareStepResult.System`. Upstream passes instructions and history separately. In Go, change only instructions by leaving the replacement unset. A whole-prompt replacement carrying system messages requires an opt-in and must be trusted.
- Prompt rejection occurs before a provider call, so focused tests and a schema-parsed UI scenario establish the new default. An existing recorded Anthropic input already opts in and continues to verify preservation at the provider boundary.
