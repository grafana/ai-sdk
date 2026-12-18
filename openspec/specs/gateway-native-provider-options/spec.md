# gateway-native-provider-options Specification

## Purpose

Define opaque native provider-option forwarding at supported Gateway scopes, consumption-backed bypass protections, and independent direct-route evidence.

## Requirements

### Requirement: Opaque options reach native adapters at supported scopes
The Gateway SHALL forward ordinary provider-option namespace objects to native adapters at their original supported call, message, content-part (including assistant custom parts), function-tool and nested tool-result file-entry and custom-entry scopes. It SHALL preserve namespace spelling, opaque namespace JSON bytes and meaningful empty/nested values without mutation, field inventories, namespace filtering, hoisting or cross-provider translation.

#### Scenario: Empty and nested options survive mapping
- **WHEN** a supported direct unary or streaming request carries namespace objects containing null, false, zero, empty strings, empty arrays, empty objects and nested JSON at the supported scopes
- **THEN** the mapped model SHALL receive the original namespaces and namespace JSON at those exact scopes, including explicitly empty namespace objects
- **AND** the input SHALL remain unchanged

#### Scenario: Irrelevant and future fields are not inventoried
- **WHEN** a direct request carries an ordinary namespace irrelevant to the selected adapter or an ordinary field absent from a Gateway inventory
- **THEN** the Gateway SHALL retain it for native interpretation rather than silently remove it or refuse it merely for being unlisted

#### Scenario: Native namespace precedence remains authoritative
- **WHEN** a request supplies competing supported native namespace aliases or a differently cased namespace
- **THEN** actual native consumption SHALL follow the adapter's existing exact matching and precedence without Gateway merging or spelling normalization

### Requirement: Native option consumption and precedence authority
Native adapters SHALL remain responsible for ordinary namespace selection, option validation, consumption and precedence. Forwarding SHALL NOT promise that unknown fields are emitted into every native HTTP request.

#### Scenario: Native option consumption and precedence authority
- **WHEN** the Gateway forwards an unknown ordinary field alongside a supported native option
- **THEN** the adapter SHALL decide selection, validation, consumption and precedence without a promise to emit the unknown field into HTTP

### Requirement: Concrete native bypass protections
The Gateway SHALL protect credentials, authorized accounts and destinations, resolved model/prompt ownership, mapped role/content unions, tool ownership and expected transport/execution against concrete option overrides. Native-specific protections SHALL depend on the actual consuming adapter, namespace, scope, recognized spelling and request precedence; they SHALL run before external provider I/O. Native precedence that already prevents an override SHALL remain authoritative.

#### Scenario: Compatible extensions cannot replace mapped ownership
- **WHEN** a matching compatible namespace at a consumed scope can override the configured model, mapped role/content, tool ownership or expected transport
- **THEN** the actual bypass SHALL fail safely before external provider I/O unless existing native precedence already prevents it
- **AND** no unauthorized native request SHALL be emitted

#### Scenario: Same spelling is ordinary in a non-consuming scope
- **WHEN** an ordinary field with a protected-looking name occurs in a namespace or scope that cannot cause that native bypass
- **THEN** it SHALL remain available to native interpretation rather than fail under a universal spelling rule

#### Scenario: Safe contextual history is not an execution override
- **WHEN** supported supplied Anthropic history carries safe compaction metadata on an assistant text part or nested caller metadata on a local assistant function-call
- **THEN** it SHALL follow native conversion without enabling an unsupported role, union or provider-tool family

#### Scenario: MCP history cannot bypass execution ownership
- **WHEN** scoped Anthropic history options would enter the native MCP tool-use conversion branch despite a local function-call's false or absent ProviderExecuted flag
- **THEN** the Gateway SHALL refuse that concrete unsupported execution path before external provider I/O
- **AND** the protection SHALL NOT reject unrelated contextual type or caller values

### Requirement: Harmless native options and safe refusal formatting
Ordinary ignored fields, safe contextual native controls and nested opaque application values SHALL NOT be rejected through blanket spelling rules or a generic field inventory. Refusals SHALL use the existing fixed safe error contract without echoing supplied contents.

#### Scenario: Harmless native options and safe refusal formatting
- **WHEN** one request supplies a protected-looking field in a non-consuming namespace/scope and another request supplies a concrete native bypass
- **THEN** the harmless request SHALL retain its value for native interpretation and the bypass request SHALL use the fixed safe error without echoing supplied content

### Requirement: Consumption-backed guard weakening audit
Before weakening global guards, the implementation SHALL record each actual consumed override path, namespace/scope, recognized spelling, native precedence, disposition and paired bypass/harmless regression case. Policy-gated relaxations SHALL also record each mode's disposition; tightenings SHALL also record the prior disposition and its source. This audit SHALL NOT introduce a new provider-field inventory or blanket all-provider scope validator.

#### Scenario: Consumption-backed guard weakening audit
- **WHEN** a change weakens a global option guard for an actual native consumed path
- **THEN** the audit SHALL record namespace/scope/spelling, native precedence, disposition and paired bypass/harmless cases without adding a provider inventory or all-provider scope validator

#### Scenario: Policy-gated relaxation
- **WHEN** a change admits a previously refused consumed path only under a configured candidate policy
- **THEN** the audit SHALL record the policy owner, the deny-by-default behavior and the configured and BYOK dispositions, with paired allowed/disallowed cases in both modes

#### Scenario: Guard tightening
- **WHEN** a change refuses a consumed path that an earlier change admitted
- **THEN** the audit SHALL record the earlier disposition and its source, the new configured and BYOK dispositions, and paired cases showing the refusal and the still-admitted values

### Requirement: Native-consumed request semantics have independent proof
Acceptance SHALL include the exact registered TypeScript Gateway client and independent Go Grafana client driving direct unary and streaming production handlers and the authenticated command. Synthetic native Anthropic, OpenAI Responses and compatible HTTP request assertions SHALL prove consumed values, scoped extensions, namespace precedence, ordinary negative controls and supplied caller history. Missing codecs SHALL remain explicit errors before model invocation.

#### Scenario: Anthropic local assistant-call caller is consumed
- **WHEN** either client sends supported local assistant function-call history carrying supplied Anthropic caller metadata
- **THEN** native fake-request assertions SHALL show the consumed assistant tool-use caller values in original history order for both invocation modes
- **AND** no response metadata codec, server-side tool execution or provider-tool activation SHALL be required

#### Scenario: Ordinary tool-result caller reaches the adapter without a consumption claim
- **WHEN** either client sends ordinary tool-role result history carrying supplied Anthropic caller metadata
- **THEN** mapped options SHALL retain it at the original result-part scope through native adapter invocation in both modes
- **AND** native request assertions SHALL reflect the adapter's existing behavior, which currently ignores caller on ordinary tool-role results, unless exact registered native semantics establish otherwise
- **AND** acceptance SHALL NOT require a native converter change or activation of deferred assistant/provider-executed result branches

#### Scenario: OpenAI and Azure history controls are consumed
- **WHEN** either client supplies supported phase, item/reference and reasoning controls under the namespace selected by the native OpenAI adapter
- **THEN** unary and streaming native fake requests SHALL reflect the same native consumption and precedence as equivalent direct adapter options

#### Scenario: Compatible scoped extensions are consumed
- **WHEN** either client supplies safe compatible configured-name call extensions and supported message/part extensions with empty and nested values
- **THEN** native fake requests SHALL retain their native request positions and meanings in both modes

#### Scenario: Deferred codec remains explicit
- **WHEN** a request requires an unsupported provider tool, approval, output-level tool-result option or other missing codec
- **THEN** it SHALL fail under the existing unsupported-family contract before model invocation rather than appear successful after dropping options

### Requirement: Supplied native history evidence is request-only
Supplied history SHALL prove only the request path, not output-derived continuation or newly activated tools.

#### Scenario: Supplied native history evidence is request-only
- **WHEN** a fake native request proves supplied caller-history consumption
- **THEN** the evidence SHALL NOT claim output-derived continuation or activation of new tool families

### Requirement: Request isolation and capture independence
Mapping, native invocation and observers SHALL NOT mutate caller inputs or reusable adapter configuration, share option values across concurrent invocations or promote options into other scopes. Operator capture policy SHALL NOT change provider-bound request or caller-result semantics. This change SHALL preserve operator/consumer capture settings and SHALL NOT reflect credential-bearing host controls.

#### Scenario: Concurrent distinct invocations remain isolated
- **WHEN** concurrent unary and streaming requests carry distinct namespace JSON and history markers through a shared handler and native adapter configuration
- **THEN** each native request SHALL contain only its own scoped values
- **AND** inputs SHALL remain unchanged and Go race checks SHALL pass

#### Scenario: Operator observation does not filter semantics
- **WHEN** equivalent direct requests execute with operator observation enabled and disabled
- **THEN** the native requests and caller-visible results SHALL be semantically equivalent
- **AND** credential-bearing rejected controls SHALL remain absent from server capture and responses

### Requirement: Evidence stays within its provenance and acceptance boundary
The implementation SHALL ship applicable specs, centralized documentation, ProviderWire/parity/module validation and focused regression tests together. Synthetic native requests SHALL remain focused test evidence and SHALL NOT be labeled recorded provider fixtures. Direct-route evidence SHALL NOT be presented as fallback eligibility, live provider acceptance or full continuation proof.

#### Scenario: Fresh bounded delivery is validated
- **WHEN** the change is considered implemented
- **THEN** registered ProviderWire, command, parity and applicable candidate-source module/boundary checks SHALL pass
- **AND** the coverage summary SHALL distinguish mapped preservation, native fake-request consumption and remaining support/evidence gaps

### Requirement: Custom-scope consumption audit
Admitting custom history and custom tool-result entries SHALL record the consumption-backed audit for each newly caller-reachable native path, with a disposition and paired bypass/harmless cases. The paths are Anthropic tool-reference `toolName` and fallback replay, OpenAI compaction `itemId`/`encryptedContent`, OpenAI-compatible stringification of custom entries, and the OpenAI Responses custom-entry drop.

#### Scenario: Compaction item reference through a configured account
- **WHEN** a caller supplies `openai.compaction` history with an `itemId` on a route whose OpenAI adapter stores responses
- **THEN** the audit SHALL record that the adapter sends an item reference within the configured account, its disposition relative to the accepted reasoning `itemId` precedent, and a regression case

### Requirement: Container consumption audit
Admitting Anthropic container skills and refusing configured container IDs SHALL record the audit for the consumed `anthropic` call-namespace `container` path (`skills` and `id`), covering case-insensitive typed decoding and custom-skill ID resolution. The dispositions SHALL be: skills policy-gated in configured mode and bounded in BYOK; `container.id` refused in configured mode with or without skills, and bounded in BYOK. Each disposition SHALL have paired bypass/harmless cases.

#### Scenario: Container ID tightening is recorded
- **WHEN** configured candidates start refusing a container ID without skills
- **THEN** the audit SHALL record it as a tightening of the `2026-10-02-forward-native-provider-options` disposition that admitted a container ID without skills

#### Scenario: Container path is recorded
- **WHEN** the skills refusal is replaced by the gateway-anthropic-skills policy and configured container IDs are refused
- **THEN** the audit SHALL record the consumed path, its dispositions per mode, the container-ID tightening and its prior source, and paired cases including a configured ID-only container refused, a BYOK ID-only container admitted, empty or null containers remaining no-ops and custom-part `container` scopes remaining inert

### Requirement: Converse candidate preserves mapped ownership

For a Bedrock candidate, the Gateway SHALL check the effective `amazonBedrock` or legacy `bedrock` call options before signing. It SHALL refuse consumed options or headers that could replace the authorized destination, mapped prompts, tool declarations or tool choice, or bypass the expected signing, transport or execution. Unrelated providers, unsupported scopes and inert aliases SHALL NOT inherit this restriction.

#### Scenario: Native raw overrides cannot replace mapped values
- **WHEN** effective Bedrock call options can override mapped prompt, inference settings, tools, output schema or choice, or switch the authorized AWS project
- **THEN** the Bedrock candidate SHALL refuse the request safely before credential retrieval and native I/O

#### Scenario: Raw tool config is checked by its actual effect
- **WHEN** the effective namespace supplies raw `toolConfig`
- **THEN** the candidate SHALL refuse it if it can inject native tools or tool choice into a request with no mapped native tool config
- **AND** an inert value that native mapping replaces with its own tool config SHALL NOT cause refusal or change the emitted tool config

#### Scenario: Caller cannot inject signing or transport headers
- **WHEN** the mapped request supplies a Bedrock signing, credential, resource-selection or transport replay header, including `X-Amz-Security-Token` with any HTTP header casing
- **THEN** the Bedrock candidate SHALL refuse it before signing, with no header value in the error

#### Scenario: Native precedence and harmless fields remain usable
- **WHEN** the request supplies safe Bedrock native fields such as `guardrailConfig`, `requestMetadata`, `serviceTier` or supported additional model settings, with a protected-looking key in an inert option alias, non-consuming scope or opaque metadata value
- **THEN** safe fields SHALL follow native conversion and precedence without mutation, blanket rejection or namespace merging
- **AND** a non-null `amazonBedrock` object SHALL keep the legacy alias inert; absent or null modern options SHALL allow legacy consumption and protections

### Requirement: Vertex uses the supported Anthropic request semantics

A configured Vertex candidate SHALL use the Go adapter's canonical
`anthropic` options and metadata namespace. The Gateway SHALL preserve
native output and warnings without reinterpreting unconsumed namespaces.
Per-attempt translation SHALL use the Anthropic semantics already supported
by Messages and Chat Completions without expanding either ingress contract.

#### Scenario: A mixed route translates to Vertex on its own attempt

- **WHEN** Messages or Chat Completions options reach a Vertex attempt
- **THEN** supported Messages effort and parallel-tool settings and Chat Completions parallel-tool settings SHALL translate to the canonical Anthropic option scope without changing another candidate's options or granting direct Anthropic-only features

#### Scenario: A direct Anthropic feature is not available on Vertex

- **WHEN** the operator tries to configure `serverFallbacks` or `skills` on a Vertex candidate
- **THEN** configuration SHALL refuse that policy
- **AND** request-time options that the Vertex adapter already warns about and ignores, such as native server-side fallbacks, SHALL retain that disposition rather than enable the feature or make it a Gateway fallback command

#### Scenario: A request attempts to override the selected Google account

- **WHEN** a configured Vertex attempt receives a caller-supplied `X-Goog-Api-Key` or `X-Goog-User-Project` header, irrespective of case
- **THEN** the candidate SHALL refuse it before native I/O, without changing the header policy of other candidates
- **AND** existing protections on authorization headers and consumed account-scoped controls SHALL still apply; otherwise supported headers and options SHALL remain available
