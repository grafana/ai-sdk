# Design

## Context

The base `7c12988c` exposes reference-only `ToolChange`. Registered Anthropic 4.0.115 at `768cd3ac4d4940cfe989a32d48dd3701d2ab835e` defines inline changes in `anthropic-language-model-options.ts`, extracts them for mapping in `convert-to-anthropic-prompt.ts`, and checks emitted definitions after fallback in `anthropic-language-model.ts`. Its prompt-conversion and forced-choice tests are the behavioral reference.

## Goals / Non-Goals

Implement the proposal through shared Anthropic conversion without introducing a second tool schema or changing the provider contract. Frontend stream parts and the orchestration tool registry are unchanged. No fixture is presented as a live recording.

## Decisions

- Add `Tool *provider.Tool` beside `ToolName`; a pointer distinguishes a definition from a reference and reuses the existing function/provider union. Removal remains reference-only. Raw options validate required variant fields. An omitted provider args map is accepted as the empty Go map, preserving provider.Tool JSON round trips; explicit null/non-object args remain invalid. Both supplied fields follow upstream's reference-first union behavior; typed values are normalized the same way. A new polymorphic interface would create an unnecessary second tool representation.
- Convert definitions with the existing tool converter and `defaultEagerInputStreaming=false`. Explicit per-tool options still apply, but generate/stream replay remains cache-stable. Provider numeric patches must be retained within inline definitions as on top-level tools.
- Gather inline names before top-level names, preserving the registered upstream precedence. Computer tools are excluded from mapping and warned/ignored during conversion. Vertex preserves its current capability gate.
- Track only emitted definitions for restriction checks, including those replayed from history; discarded initial-system definitions cannot conflict. Named fallback validates provider names, while JSON fallback also checks the original SDK name.
- For requests with inline definitions, defer declared-tool conversion until after prompt conversion so the shared four-breakpoint budget follows upstream prompt-first order. A direct pinned-package probe confirmed one cached inline tool wins over the fourth cached declared tool. Requests without inline definitions retain existing ordering.
- The inline beta supersedes the reference beta within a message containing both forms. A separate reference-only message can still require its own beta, matching upstream.
- For messages containing inline definitions, a message cache marker belongs on text when present; otherwise it belongs on the last change unless that inline definition has its own marker. General reference-only placement is left to #1114.

## Risks / Trade-offs

- Public API addition permits invalid combinations → validate removal/definition and variant fields before HTTP; preserve reference-first raw semantics.
- #1114 edits adjacent conversion → keep this packet independent and document potential integration conflict.
- Synthetic HTTP request tests establish request behavior, not live provider acceptance → document the coverage gap; preserve all recorded inputs.
- Existing top-level `none` behavior intentionally retains tools → preserve it and extend choice handling to inline tools without changing the recorded deviation.

## Migration Plan

Additive API; existing keyed ToolChange literals and raw reference forms remain valid. Unkeyed composite literals need the added field. Rollback removes use of Tool and retains reference changes.
