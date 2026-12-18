# gateway-anthropic-skills Specification

## Purpose
Define how the Gateway admits Anthropic container skills and container IDs (`providerOptions.anthropic.container`): skills policies for listed operator and stack candidates, static request bounds enforced at native consumption, configured refusal of caller container IDs, BYOK admission, and the account-scoping boundary for skills and containers.

## Requirements

### Requirement: Candidate skills policy configuration
A configured candidate (route `primary` or `fallback` entry) in the operator catalog or a listed `ModelCatalog` route SHALL accept an optional `skills.allow` list of entries, each with `type` (`anthropic` or `custom`), `skillId` and optional `versions`. An absent policy SHALL admit no skill. The policy SHALL apply to that candidate alone and SHALL NOT appear in discovery, errors or inference responses. It SHALL NOT be supplied through caller controls.

#### Scenario: Policy on a direct Anthropic candidate
- **WHEN** an `anthropic` primary declares `skills.allow: [{type: anthropic, skillId: pptx}]`
- **THEN** configuration SHALL load, keep the policy for that candidate only, and leave discovery rows unchanged

#### Scenario: Custom skill entry
- **WHEN** a policy lists `{type: custom, skillId: skill_01X}`
- **THEN** it SHALL match a request custom skill whose `providerReference.anthropic` resolves to `skill_01X`

#### Scenario: Policy is absent
- **WHEN** a candidate omits `skills`
- **THEN** that candidate SHALL refuse every non-empty container skills list

### Requirement: Strict skills policy validation
Model catalog validation (the `model_catalog` setting) SHALL fail before secret resolution or provider construction when a policy is on a candidate whose provider type is not `anthropic`, or when `allow` is empty. It SHALL also fail when an entry has an unknown type, an empty, blank, invalid UTF-8 or over-128-byte `skillId` or version, a repeated `(type, skillId)`, a repeated version, or an empty `versions` list. Strict YAML SHALL reject unknown policy fields, and errors SHALL NOT echo values.

#### Scenario: Policy on an unsupported provider type
- **WHEN** an `openai` or `openai-compatible` candidate declares `skills`
- **THEN** startup SHALL fail with a diagnostic naming the candidate path before serving requests

#### Scenario: Malformed allowlist
- **WHEN** a policy has an empty `allow`, an unknown type, a repeated entry, an empty `skillId` or an empty `versions` list
- **THEN** startup SHALL fail with a diagnostic naming the candidate path and without the configured values

#### Scenario: Candidate duplicate detection is unchanged
- **WHEN** two fallback entries share provider and model but carry different policies
- **THEN** startup SHALL reject the repeated candidate as before

### Requirement: Single skills policy per destination
All configured candidates, in any route, that name the same provider instance and backend model SHALL carry an equal skills policy (compared as sets, ignoring order) or all omit it. Otherwise model catalog validation SHALL fail before secret resolution, naming the conflicting candidate paths without values, so routing's destination dedup cannot change which policy applies.

#### Scenario: Shared destination with differing policies
- **WHEN** route `a`'s primary and route `b`'s fallback both name provider `anthropic-main` and model `claude-x`, and only one of them declares `skills`, or both declare different allow lists
- **THEN** startup SHALL fail with a diagnostic naming both candidate paths and no skill IDs

#### Scenario: Shared destination with equal policies
- **WHEN** two routes name the same provider instance and backend model with allow lists that differ only in entry or version order
- **THEN** the catalog SHALL load, and a routed call that skips the repeated destination SHALL apply the same policy whichever placement is kept

### Requirement: Static skill request bounds
Each native Anthropic attempt SHALL validate any non-empty skills list in the `AnthropicOptions` the adapter consumes, before native I/O in both modes. The list SHALL have at most 20 entries. Each type SHALL be checked first and SHALL be `anthropic` or `custom`. Each resolved skill ID SHALL be non-empty valid UTF-8 of at most 128 bytes; an empty version SHALL count as omitted, and any other version SHALL meet the same bound. Resolved `(type, ID)` pairs SHALL be distinct.

#### Scenario: Bounds exceeded or malformed
- **WHEN** a request carries 21 skills, an unknown type, an empty or over-long resolved ID, an over-long or invalid UTF-8 version, a repeated skill, or a custom skill without `providerReference.anthropic` (including one set only by `skillId`)
- **THEN** the attempt SHALL fail with the existing unsupported-request error before its native request, without echoing skill or container IDs

#### Scenario: Empty version is omitted
- **WHEN** a skill sends `version: ""`
- **THEN** the bounds SHALL treat it as an omitted version and the adapter SHALL send no `version`

#### Scenario: Empty or absent skills
- **WHEN** `container` is absent or `container.skills` is null or empty
- **THEN** no skills check SHALL run, and any `container.id` SHALL follow "Configured accounts refuse container IDs"

### Requirement: Policy-gated configured skills
On a configured candidate, every requested skill SHALL match an allow entry by type and resolved ID. When that entry lists `versions`, the request SHALL carry one of them, matched literally; an omitted or empty request version SHALL match only an entry without `versions`, and `"latest"` SHALL NOT match an omitted version. Checks SHALL run on each attempt after per-attempt translation, in unary and streaming modes.

#### Scenario: Allowed Anthropic skill
- **WHEN** a candidate allows `{type: anthropic, skillId: pptx}` and the call sends that skill with the code-execution tool
- **THEN** the native request SHALL carry `container.skills: [{type: anthropic, skill_id: pptx}]` with the required skills betas

#### Scenario: Disallowed skill or version
- **WHEN** a call sends an unlisted skill or a version outside the entry's `versions`
- **THEN** that candidate SHALL fail with the existing unsupported-request error before its native request

#### Scenario: Mixed candidate policies
- **WHEN** the primary has no policy and the next candidate allows the requested skills
- **THEN** the primary SHALL make no native request, the configured chain SHALL advance to the next candidate (the unsupported-request error is not a provider API error, so the default fallback decider advances), and the policied candidate SHALL serve the request

#### Scenario: No candidate allows
- **WHEN** no candidate of a configured route allows the requested skills
- **THEN** the call SHALL return the fixed invalid-request error and no candidate SHALL make a native request

#### Scenario: Routed chain uses each candidate's own policy
- **WHEN** a configured caller calls an unpolicied route with `gateway.models` naming a route whose candidate, on a different destination, allows the requested skills
- **THEN** the unpolicied candidate SHALL make no native request, the routed chain SHALL advance, and the policied candidate SHALL serve the request under its own policy, granting nothing the caller could not get by calling that route directly

### Requirement: Configured accounts refuse container IDs
On a configured candidate, a non-empty `container.id` in the `AnthropicOptions` the adapter consumes, with or without skills, SHALL fail that candidate's attempt with the fixed invalid-request error before its native request, after per-attempt translation, in unary and streaming modes, without echoing the ID and with no opt-in. An empty ID SHALL count as omitted. BYOK SHALL admit a `container.id` of at most 128 bytes of valid UTF-8 and refuse any other non-empty ID before native I/O.

#### Scenario: Configured container ID without skills
- **WHEN** a configured caller sends `providerOptions.anthropic.container: {id: "container_x"}` to an Anthropic candidate
- **THEN** that candidate SHALL make no native request, and if no other candidate serves, the call SHALL return the fixed invalid-request error without the ID

#### Scenario: Configured container ID with allowed skills
- **WHEN** a configured caller sends allowed skills together with `container.id`
- **THEN** that candidate SHALL fail with the existing unsupported-request error before its native request

#### Scenario: Heterogeneous configured chain
- **WHEN** a configured route's Anthropic primary receives a `container.id`, from the caller or from its own translation, and its fallback is an OpenAI or OpenAI-compatible candidate
- **THEN** the Anthropic candidate SHALL make no native request and the fallback SHALL serve the request

#### Scenario: Container metadata is still returned
- **WHEN** a configured Anthropic response reports a container
- **THEN** `providerMetadata.anthropic.container` SHALL be returned unchanged, and a later request that sends its ID SHALL be refused

#### Scenario: BYOK container ID bounds
- **WHEN** an Anthropic BYOK call sends a `container.id` over 128 bytes or with invalid UTF-8
- **THEN** it SHALL return the existing unsupported-request error before any native request, without echoing the ID

### Requirement: BYOK skills admission
Request-account (BYOK) invocation SHALL NOT consult configured skills policies. It SHALL admit `anthropic` and `custom` skills that satisfy the static bounds, and a `container.id` that satisfies the container-ID bound, before any account attempt and again on each account after translation, in unary and streaming modes.

#### Scenario: BYOK custom skill with container ID
- **WHEN** an Anthropic BYOK call sends a bounded custom skill and a bounded `container.id`
- **THEN** the native request on the caller's account SHALL carry both unchanged, regardless of any configured policy

#### Scenario: BYOK bounds violation
- **WHEN** an all-Anthropic BYOK chain receives skills that violate the static bounds
- **THEN** it SHALL return the existing unsupported-request error with zero account attempts and no overview

#### Scenario: BYOK bounds violation in a mixed routed chain
- **WHEN** a routed BYOK chain with an Anthropic account and an OpenAI fallback model receives skills that violate the static bounds
- **THEN** the Anthropic attempt SHALL fail before its native request, and the OpenAI candidate SHALL serve the request

### Requirement: Operator-account skill scoping
Custom skills on operator-catalog candidates SHALL be treated as operator-owned resources shared with every caller of the allowing candidate. The Gateway SHALL NOT offer per-tenant or per-namespace skill scoping for an operator-catalog candidate. Documentation SHALL state that listed custom skills are shared by all callers of that candidate, that skill-generated files remain in the operator's account, and that configured models refuse caller container IDs, so container reuse needs BYOK.

#### Scenario: Two tenants call one candidate
- **WHEN** callers from different namespaces call an operator-catalog candidate that allows a custom skill
- **THEN** both SHALL be admitted under the same policy, and neither SHALL be able to select an unlisted skill

### Requirement: Skills evidence boundary
Acceptance SHALL use synthetic native requests through the Go and TypeScript Gateway command tests for policy, bound and container-ID cases, in both registered clients, plus the direct Go replay of the upstream `anthropic/upstream/code-execution-pptx-skill` fixture. Fixture inputs SHALL NOT change. This evidence is local; it SHALL NOT claim live skill execution, Files API retrieval or container reuse across requests.

#### Scenario: Local skills evidence
- **WHEN** the change is accepted
- **THEN** the Gateway command tests SHALL show an allowed skill reaching the fake Anthropic backend with the skills betas, a disallowed skill refused and a configured `container.id` refused, for both clients, and the direct Go replay of the pptx fixture SHALL pass against unchanged inputs

### Requirement: Stack-account skill scoping
Stack-catalog custom skill IDs SHALL resolve only under the selected candidate's provider account. The Gateway SHALL NOT use an operator key or look up a Gateway resource to resolve a skill reference. Documentation SHALL state that a grant shares the skill with all callers who can invoke the candidate, subject to the saved account's workspace permissions.

#### Scenario: Skill available only with a different key
- **WHEN** a listed stack candidate allows a custom skill ID but its saved provider key has no access to that skill
- **THEN** the Gateway SHALL NOT try another key to access that skill on that candidate's attempt
