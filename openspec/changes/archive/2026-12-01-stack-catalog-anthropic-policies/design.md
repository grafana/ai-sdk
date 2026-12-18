## Context

`stackcatalog.Parse` converts the generated `Target` to `config.Primary`, then calls `config.File.ValidateShape`. Conversion currently drops both policies because the kind has no fields for them. Admission calls Parse on create and update; the runtime also calls it with the stored spec and available decrypted keys. Stack selection currently hands `newCandidate` an empty Anthropic policy.

The pinned Vercel source and tests (`@ai-sdk/anthropic` 4.0.110, commit `0411a13df36b20bf6c67c82c1056e99d0e48257b`) resolve custom skill IDs through `providerReference.anthropic` and forward a non-empty fallback chain or `"default"`. The catalog grants are Gateway configuration, not upstream wire options. This change reuses the existing Gateway checks and does not change native serialization, upstream pins or fixtures.

## Design

Add typed optional objects to CUE and convert them to the existing config types before `ValidateShape`. Reuse its Anthropic-only, value, duplicate and per-destination consistency checks. Keep absent policies nil; in particular do not normalize an explicitly empty `versions` list into an omitted one. Admission gives a field path and reason without policy values or keys. Runtime keeps the fixed catalog configuration error for invalid stored policies.

Use `anthropicPolicy(descriptor)` when constructing a stack candidate, as the operator path does. The existing native guard checks the translated options before each unary or streaming provider call. Policy refusals follow the current attempt/fallback behavior. Listed IDs and aliases still win; a synthesized unlisted candidate gets neither grant even if a different listed name targets the same destination. Keep existing routing order and deduplication. Do not add grants to discovery.

## Decisions for approval

| Decision | Options and recommendation |
| --- | --- |
| Default server fallback and the blocklist | Allow both, disallow default everywhere on stacks, or reject the combination on that instance. **Recommend rejecting the combination**: Anthropic chooses the model, so the Gateway cannot prove it is unblocked. Also reject exact overlaps with explicit fallback models, even when serve-every-model is off. Use the existing candidate/blocklist check and, where available, the shared operator/stack validation rather than adding a parallel pass. Keep `config.ValidatePublicID` for public IDs and blocklist entries; do not apply that grammar to opaque server-fallback model IDs. |
| Skill sources | Allow both existing types, or restrict stacks to built-in skills. **Recommend both**: a custom reference resolves to an ID, not a URL, credential or Gateway resource lookup. It is sent with only the selected instance's stored key to its existing checked destination; Anthropic controls workspace access. If a stack deliberately uses a key from a shared workspace, that workspace's permissions apply. Document that a grant shares the skill with every caller of the candidate and does not allow container IDs. No new source or endpoint rules. |
| Limits | Reuse the existing bounds, or add per-list caps for stacked grants. **Recommend no new caps**: retain the shared policy field limits, the 20-skill native request limit and exact, distinct fallback model checks. Grafana already bounds the stored object's size; the operator YAML document cap does not apply to stack resources. |
| Catalog UI | Add full policy editing, silently carry/drop grants on retarget, or keep policy editing API-only and prevent hidden retargeting. **Recommend API-only with a narrow retargeting guard**. Existing code preserves candidate fields: `modelDraft` keeps target objects, `TargetFields` spreads them, fallback reordering moves whole targets, `modelFromDraft` and `withModel` retain the targets, and `updateModelCatalog` sends the spec as-is. This does not drop policy fields on an ordinary save, but the same spreads would silently move a grant to a different provider or model. Keep metadata edits, fallback reordering, and intentional removal; direct retargets of policy-bearing entries to the API. Selecting a suggested fallback keeps the target and its policy on the same destination. |

## Evidence

Test admission create/update and request-time rechecks, including both blocklist conflicts, missing/invalid policies, repeated destinations, and secret-safe errors. Test the real stack selection with synthetic Anthropic transport in unary and streaming, checking the saved key, allowed and refused options, and zero provider I/O for a refusal. Cover an unlisted selector sharing a destination with a listed grant. Round-trip both policy fields through the API and a page save against Grafana in CI; add focused frontend coverage for preservation and the retargeting guard.
