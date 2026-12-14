## ADDED Requirements

### Requirement: Provider pings stay internal to SDK calls

The Gateway execution runtime and response extension pipeline SHALL discard typed provider pings before output lifecycle validation, inspection and adapter projection. Pings SHALL NOT restart the shared stream idle timeout.

#### Scenario: Provider pings surround a valid response

- **WHEN** a provider emits pings before, within or after valid lifecycle parts
- **THEN** the inbound adapter SHALL receive only the non-ping parts in their original order
- **AND** a closed provider stream SHALL retain its ordinary clean-close decision

#### Scenario: Keep-alives without model parts

- **WHEN** no other part is delivered within the idle interval
- **THEN** the idle wait SHALL expire even if the provider sends pings

## MODIFIED Requirements

### Requirement: Stream wait outcomes
Each wait for a stream part SHALL return exactly one outcome: a part, closed, canceled, deadline, idle timeout, invalid output or finished. Deadline and canceled SHALL follow the request context's error. The idle duration SHALL start when setup returns the stream and restart at each later wait, after the adapter has represented the previous part. Every outcome other than a part SHALL cancel the model context before it is returned. Invalid output and finished SHALL be sticky.

#### Scenario: Each outcome
- **WHEN** a non-ping part arrives, the stream closes without a finished segment, the request is canceled, the deadline expires, no non-ping part arrives within the idle duration, a non-ping part violates a lifecycle rule or the stream closes after an accepted finish
- **THEN** the wait SHALL return part, closed, canceled, deadline, idle timeout, invalid output or finished respectively

#### Scenario: Activity resets idle time
- **WHEN** represented parts arrive within each idle interval for longer than one idle duration in total
- **THEN** no idle timeout SHALL occur

#### Scenario: Context ends while waiting
- **WHEN** the request context ends while a wait is pending
- **THEN** the model context SHALL be canceled before the outcome is returned

#### Scenario: Sticky terminal outcomes
- **WHEN** an adapter waits again after invalid output, while the provider keeps sending parts, or after finished
- **THEN** the wait SHALL return the same outcome without reading from the provider

### Requirement: Shared stream output validation
The runtime SHALL validate each non-ping provider part before an adapter receives it. The rules are: the start position, response segments, text and reasoning IDs, the tool input, call, preview, result and approval phases (including calls seeded from history), finish preconditions and a registered finish reason. A violation SHALL end the stream with the invalid-output outcome. Each adapter SHALL retain its own representation checks and protocol mappings.

#### Scenario: Start position
- **WHEN** a `stream-start` part arrives after any other non-ping part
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
- **WHEN** a part other than `response-metadata`, raw, provider error or ping arrives after an accepted `finish`, including a second `finish`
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
