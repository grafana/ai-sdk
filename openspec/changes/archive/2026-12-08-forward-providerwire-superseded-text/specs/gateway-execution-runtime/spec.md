## MODIFIED Requirements

### Requirement: Shared stream output validation
The runtime SHALL validate each provider part before an adapter receives it. The rules are: the start position, response segments, text and reasoning IDs, the tool input, call, preview, result and approval phases (including calls seeded from history), finish preconditions and a registered finish reason. A violation SHALL end the stream with the invalid-output outcome. Each adapter SHALL retain its own representation checks and protocol mappings.

#### Scenario: Start position
- **WHEN** a `stream-start` part arrives after any other part
- **THEN** the wait SHALL return invalid output, and a first `stream-start` SHALL be accepted

#### Scenario: Response segments
- **WHEN** a `response-metadata` or a non-interrupted `finish` arrives while text, reasoning or tool input is open, or any `response-metadata` or `finish` arrives while a tool preview is pending, in the stream or in history
- **THEN** the wait SHALL return invalid output, while an accepted `response-metadata` SHALL open a new segment, at the start of the stream, after content or after a `finish`

#### Scenario: Interrupted finish with open blocks
- **WHEN** a finish with unified reason `interrupted` meets all finish preconditions other than having open text, reasoning or tool-input blocks
- **THEN** ProviderWire SHALL receive it unchanged; the runtime SHALL end the segment and discard active text and reasoning state without synthesizing any parts
- **AND** every open tool input SHALL be abandoned, with its ID still reserved for the whole stream; it SHALL NOT resume or yield a tool call in a later segment
- **AND** extension validation SHALL use the same policy as the adapter for inspection and observation: ProviderWire SHALL receive the interruption unless a response inspector denies it, and native adapter streams SHALL get the invalid-output outcome without passing that finish to a response inspector

#### Scenario: Parts after a finish
- **WHEN** a part other than `response-metadata`, raw or provider error arrives after an accepted `finish`, including a second `finish`
- **THEN** the wait SHALL return invalid output

#### Scenario: Text and reasoning IDs
- **WHEN** a text start has an empty ID, overlaps an active text (unless the call accepts superseded text) or reuses an ID within its segment, a text delta or end names an inactive ID, a reasoning start has an empty ID or reuses one within its segment, or a reasoning delta or end names an inactive ID
- **THEN** the wait SHALL return invalid output, while concurrent reasoning blocks with distinct IDs, and text or reasoning IDs reused in a later segment, SHALL be accepted

#### Scenario: Superseded text
- **WHEN** ProviderWire opts into superseded text and a text start with an unused, nonempty ID arrives while another text block is open
- **THEN** the part SHALL be accepted without synthesizing any part, the new block SHALL be the active text block, and the earlier ID SHALL stay reserved for its segment without accepting any later delta or end
- **AND** a finish or response metadata SHALL still require the active block to have ended, and an interrupted finish SHALL still discard it
- **AND** extension validation SHALL use the same policy as the adapter: ProviderWire SHALL receive the retired block unless a response inspector denies it, and native adapter streams SHALL get the invalid-output outcome at that text start

#### Scenario: Tool phases
- **WHEN** a tool part has an empty ID or a missing tool name, skips or repeats a phase, changes the tool name, reuses a tool ID in any segment, starts input for an ID seeded from history in any phase, carries a forbidden provider-executed, dynamic or preliminary flag, re-emits a history call without the provider-executed flag or a second time, or has an empty, invalid or `null` result
- **THEN** the wait SHALL return invalid output

#### Scenario: Results across segments and from history
- **WHEN** a stream emits the result of a call from an earlier segment, or of a call pending in history, with the same tool name
- **THEN** the part SHALL be accepted

#### Scenario: Approvals
- **WHEN** an approval names a call that is not a provider-executed call awaiting its first result, or one already approved, has an empty approval ID or reuses one anywhere in the stream, is provider-executed, or carries any dynamic or preliminary value, even false
- **THEN** the wait SHALL return invalid output

#### Scenario: Finish preconditions
- **WHEN** a finish carries warnings, lacks a finish reason or usage, or has an unregistered unified finish reason
- **THEN** the wait SHALL return invalid output

#### Scenario: Unknown part type
- **WHEN** a part has a type that is not a LanguageModelV4 stream part
- **THEN** the wait SHALL return invalid output

#### Scenario: Pass-through parts
- **WHEN** an error or raw part arrives, in a segment or after a `finish`
- **THEN** the runtime SHALL deliver it without changing segment, text, reasoning or tool state, and it SHALL still consume the start position, so a later `stream-start` SHALL return invalid output

### Requirement: Test-only adapter evidence
Tests SHALL include a minimal HTTP adapter, not ProviderWire, built only on the runtime and the host contract, with its own response and host-error format. For identical fake models under the same stream validation policy, it SHALL show the same deadline, cancellation, drain, classification, policy, attempt-view and invalid-output outcomes as ProviderWire, with invalid output at the same part. It SHALL NOT be shipped.

#### Scenario: Matching outcomes
- **WHEN** the same fake model scenarios run through the test adapter and ProviderWire under the same stream validation policy
- **THEN** both SHALL report the same category, reason, model-call count, drains and attempt view for every scenario

#### Scenario: Invalid output at the same part
- **WHEN** the same fake model emits a part that violates a stream lifecycle rule of any class under both policies, or returns a unary result that violates a unary rule
- **THEN** the test adapter SHALL receive invalid output after as many accepted parts as the provider parts ProviderWire processed before its internal terminal error, or SHALL receive the unary invalid-output error

#### Scenario: ProviderWire opt-in policies
- **WHEN** a fake model emits a finish with unified reason `interrupted` while text is open, or a text start with an unused ID while another text block is open
- **THEN** ProviderWire SHALL forward the output under its opt-in policies, and the test adapter, which uses the strict default policy, SHALL receive invalid output at the first part the strict policy rejects

#### Scenario: Stream end through the test adapter
- **WHEN** the fake model closes after a finish, closes after a later response-metadata, or stalls after a finish until the request is canceled
- **THEN** the test adapter SHALL report success, an internal failure or cancellation respectively, as ProviderWire does

#### Scenario: Inconsistent history through the test adapter
- **WHEN** the test adapter makes a call whose prompt history is inconsistent
- **THEN** it SHALL receive the invalid-request category with zero model calls, as ProviderWire does

#### Scenario: Translation through the test adapter
- **WHEN** the test adapter supplies a translator on a call over a fallback model
- **THEN** each attempt SHALL see the translation for its own target, as specified for per-attempt translation
