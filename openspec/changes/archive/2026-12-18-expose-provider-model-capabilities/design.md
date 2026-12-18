# Design

## Context

The [registered baseline](../../../../test/conformance/upstream.yaml) is `ai@7.1.5`, `@ai-sdk/anthropic@4.0.120`, `@ai-sdk/openai@4.0.134`, and `@ai-sdk/provider-utils@5.0.92` at `vercel/ai` `2c6308e7`, with `@ai-sdk/provider@4.0.40` at `2052b77a`. The source manifests at those commits match the pins. The issue's historical evidence predates the current reference.

| Pinned source | Behavior to preserve |
| --- | --- |
| `provider/src/model-capabilities.ts` | `ModelCapability` is `true`, `false`, `'unknown'`, or `{ condition: string }`. Conditions describe support and are not expressions. A missing section, field, or effort list is not a denial. `ModelEntry` can also carry private request config. |
| `provider-utils/src/get-model-capabilities.ts` | The generic helper returns `{ provider, modelId, endpoints }` or `undefined`. It looks for an own exact key, then an own `'*'` only if the exact key is absent; an exact entry with value `undefined` does not fall through. It projects the union of capability and option sections, maps each operation to one or more endpoint names (defaulting to the operation name), and emits each defined option's description and support, defaulting missing support to `'unknown'`. Request config is not returned. |
| `anthropic/src/anthropic-model-catalog.ts` | The public function is its own projection, not a call to the generic helper. It accepts only exact keys from documented rows, returns `messages` with operation `language`, removes the internal `supportsXhighEffort` reasoning flag, and publishes the provider option descriptions and support. The private resolver can also classify non-public rows and model families. |
| `openai/src/openai-model-catalog.ts` | The public function is also its own projection. It uses exact own keys in the combined catalog, plus the image alias table. It includes only declared `responses` and `chat` language endpoints and projects them differently: among other differences, Chat omits `max` reasoning effort, forces audio and video inputs to unsupported, and can override logprobs support. Only Responses publishes provider-option metadata. The public result does not expose internal request config, `discontinued`, or internal language sub-endpoint flags. |

The four packages export the corresponding types, helper, and lookups through their root indexes. The pinned OpenAI capability tests exercise public endpoint-specific audio and video for `gpt-6.3-astra` and separately exercise its private resolver. Anthropic's unknown-model max-token tests exercise request fallback, not the public lookup. The pin has no standalone tests next to `model-capabilities.ts`, `get-model-capabilities.ts`, or the catalog modules. The pinned documentation generator reads the source catalogs directly; its tables are not a substitute for the public projections.

A read-only evaluation of the pinned source found 15 Anthropic IDs (all `messages`) and 65 OpenAI IDs, including 3 image aliases outside `openaiModelCatalog`. OpenAI publishes `responses`, `chat`, `embedding`, `image`, `transcription`, `speechTranslation`, `speech`, `decision`, `realtime`, and `live`. The `live` endpoint has operation `realtime`; `gpt-6-luna` includes `decision` as well as its language endpoints. The pin publishes no `completion` endpoint. Neither public lookup implements the generic helper's `'*'` behavior. For example, `claude-opus-4-1` and `gpt-4o-mini-tts-2025-03-20` are known to other upstream code but yield no public result.

## Goals / Non-Goals

- Match the public catalog results, including metadata for operations and options the Go adapters do not implement. Do not audit live acceptance or equate catalog data with Go constructor support.
- Add no model interface methods, public catalog registration or wildcard resolver, discovery API, JSON wire contract, or new runtime dependencies. Do not extend the lookup to other providers or transports. Gateway discovery, advisory model ID lists, and request-time policy remain separate.

## Decisions

### 1. Use one typed Go result, with package-level lookups

Expose the same signature in the `anthropic` and `openai` packages:

```go
func LookupModelCapabilities(modelID string) (provider.ModelCapabilitiesResult, bool)
```

Put the shared types in the leaf `provider` package. Both provider modules already depend on it; the result is provider metadata, not root orchestration or `LanguageModelV4` behavior.

```go
type ModelCapabilitiesResult struct {
    Provider  string
    ModelID   string
    Endpoints map[ModelEndpoint]EndpointCapabilities
}

type EndpointCapabilities struct {
    Operation       ModelOperation
    Capabilities    OperationCapabilities
    ProviderOptions map[string]ModelProviderOption
}

type ModelProviderOption struct {
    Description string
    Support     ModelCapability
}
```

`ModelEndpoint` and `ModelOperation` are distinct named string types with constants preserving the upstream spellings (such as `EndpointMessages`, `EndpointLive`, `OperationLanguage`, and `OperationRealtime`). `OperationCapabilities` is a sealed interface with concrete value structs for the published operations: `LanguageCapabilities`, `EmbeddingCapabilities`, `ImageCapabilities`, `TranscriptionCapabilities`, `SpeechTranslationCapabilities`, `SpeechCapabilities`, `DecisionCapabilities`, and `RealtimeCapabilities`. A caller can select an endpoint by name and use a type switch on its capability value. Do not add types for operations absent from these public results just to mirror the full TypeScript contract.

The language type has typed `Inputs`, `ObjectGeneration`, `Tools`, `Reasoning`, and `Sampling` sections. Optional fields capture the actual public extensions: Anthropic adds fields such as `Tools.ComputerUse`, `Reasoning.BetweenTools`, `Sampling.TopK`, `StructuredOutput.Native`, and `Compaction`; OpenAI adds fields such as `Tools.WithReasoning`, `ServiceTiers`, and `PromptCache`, with `Tools.Async`, `Tools.VideoRead`, and `ConfigurationUpdates` only on Responses. For example, `Tools.VideoRead` uses `*bool` so that `nil` on Chat differs from an explicit `false` on Responses. For image sizes, expose a typed value with a preset list or a description; preserve a missing numeric limit separately from zero. A nil effort slice means undeclared, not an explicitly empty list. Preserve order where the source returns arrays and provider option names exactly as keyed upstream.

Return the zero result and `false` for an unlisted ID. Do not normalize case, trim, strip prefixes or dates, or special-case pseudo-properties. Preserve the queried ID for published aliases. The caller owns mutable maps, slices, and pointers in the returned snapshot; none may mutate catalog data or later results.

**Why this shape:** A `(value, bool)` lookup matches Go map semantics and does not confuse an unlisted ID with an option of unknown support. A shared result supports generic consumers without requiring a model instance. Typed operation values avoid forcing callers to decode nested `map[string]any` or raw JSON, while extension fields retain endpoint detail instead of reducing the result to portable flags. The endpoint map preserves endpoint names without multiplying provider-specific result types.

### 2. Make support a tagged value, separate from absence

`ModelCapability` has `State CapabilityState` and `Condition string`. The named enum has `CapabilityUnknown` (zero value), `CapabilityUnsupported`, `CapabilitySupported`, and `CapabilityConditional`. Only conditional values carry condition text, unchanged from upstream. Fields declared as upstream plain booleans remain Go booleans. An optional support field uses a pointer; a missing option is absent from the map, not filled with an `unknown` entry by Go. Expected unknown options are those the public TypeScript result actually includes.

For example, `anthropic.LookupModelCapabilities("claude-sonnet-5-5")` reports `messages` computer use as conditional with `Requires computer_toolset_20260801.`, audio as unsupported, and `taskBudget` as unknown. The caller can display the condition alongside the option or capability; lookup never evaluates it. A boolean-plus-string representation alone cannot distinguish all four states, and a string-only model would lose the published boolean semantics.

### 3. Generate and verify against the registered public projections

1. In `test/conformance/tools`, derive versions and the source commit from `test/conformance/upstream.yaml`. Use the existing frozen pnpm dependencies; verify installed package versions before exporting. Import the public lookups from the npm package roots. Import the two catalog key sets from the pinned `/internal` exports for enumeration only.
2. Enumerate OpenAI image aliases without a maintained list. `openaiImageModelMaxImagesPerCall` is exported by the pinned **source module** but not by the npm root or `/internal` entry point. Read the exact source with `git show <pin>:<path>` from the upstream object store and load the catalog module using the pinned Node toolchain's TypeScript stripping. Both source catalog modules have only type imports at this pin. Use the keys of that export together with the combined catalog keys. Verify the discovered source and npm catalog keys and the public projection agree at the pin, including aliases. In hosted CI, reuse the `parity-baseline` upstream object store and fetch the exact registered commit if needed; no upstream checkout is required. Missing source, mismatched versions, or unexpected export shapes fail the check rather than falling back to another revision or omitting rows.
3. Export canonical JSON from the npm public functions for every discovered ID, with recursively sorted object keys, original array order, no timestamps, and JavaScript `undefined` properties omitted. Include named negative probes for undocumented rows, custom IDs, unlisted dated or prefixed variants, `'*'`, `constructor`, and `__proto__`. Reject a missing result for a discovered public ID or an unexpected result for a negative probe. Baseline counts are observations, not a hand-maintained inventory.
4. Generate checked-in Go literals from that export; keep one generated runtime table per provider. Generation rejects unknown endpoints, operations, fields, and support shapes until the new pin's projection is reviewed. Normal Go tests and library builds use only the generated Go data. The check command regenerates to temporary storage and fails on drift, then runs a differential test through the public Go lookups, comparing the full result to a fresh canonical export, including omissions, descriptions, conditions, arrays, and misses. This normalization is test tooling, not a public marshaling contract. Run the check in `parity-baseline` CI and from `mise run parity-check`; document regeneration in the baseline upgrade workflow.

**Why generate:** Copying values manually would miss aliases, new operations, or changed public projection logic. Generating from raw internal rows instead of invoking public functions would reimplement the provider-specific projections. Generated Go literals avoid a runtime parser and leave a reviewable diff per pin; the verification uses no provider API calls or credentials.

### 4. Keep request policy independent

`providers/anthropic/models.go` classifies Claude families across direct and Vertex IDs and controls max tokens, thinking rewrites, and tool/sampling warnings. `providers/openai/models.go` classifies families and special cases such as Mantle to drive request behavior. Unlike the catalog, both intentionally handle IDs without a public row; they also use fields the public projection strips or never carried. Reusing either classifier as a catalog source would invent support. Feeding a public catalog result back into a classifier would drop request inputs and change fallbacks. Leave both files' policy and advisory ID lists unchanged. Sharing generated source data for private request policy would need its own scope, parity evidence, and review.

## Risks / Trade-offs

- **Typed API needs review when the pin adds fields.** Fail generation on unmatched data so a baseline upgrade cannot silently lose metadata. Add only fields that the public projection exposes.
- **Full snapshots cost copying.** Clone mutable members in each result and test isolation. Catalog calls are advisory lookups, not part of inference or streaming.
- **Metadata can outlive model availability or cover endpoints absent from Go.** State the boundary in godoc and the capability spec. Keep `ModelIDs()` and Gateway catalog behavior unchanged. This is a parity-preserving Go adaptation, not evidence of live support.
- **The npm internal enumeration and source image export can change.** Keep enumeration in the conformance tooling, fail closed on drift, and re-verify after pin updates. The public Go runtime has no dependency on those exports.

## Migration Plan

Additive and opt-in. Existing callers need no migration. On future baseline changes, regenerate the catalog and review the evidence together with the pin and lockfile. Record the new automated provider capability surface in `test/conformance/PARITY.md`. No provider request, SSE, or Gateway snapshots change.
