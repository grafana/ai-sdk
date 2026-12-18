# Spec Delta

## MODIFIED Requirements

### Requirement: Best-effort delivery and event-local current errors

Unary result/stream finish SHALL optionally carry providerMetadata.gateway.execution.

#### Scenario: Best-effort delivery and event-local current errors policy
- **WHEN** a configured or request-account invocation is observed and its result or failure is delivered
- **THEN** Unary/setup failures SHALL optionally add top-level providerMetadata; committed errors SHALL optionally add error.data.providerMetadata and a current nativeError summary. Existing mapped message/type/code/status/retry fields SHALL preserve classification and retry behavior. Post-selection native failures SHALL remain ordered event-local data and SHALL NOT be retained in finish history. No raw diagnostic tree, separate endpoint field, new event, accessor or public error type SHALL be added. Enrichment SHALL be encoded once with the primary output and SHALL NOT be omitted for size; a failure document SHALL fall back to its fixed base document only when that encoding fails.

#### Scenario: Leading and later stream errors
- **WHEN** a selected provider emits multiple errors followed by valid content and finish
- **THEN** both clients SHALL retain each current summary in its own event, preserve error/content/finish order and expose the selected destination without finish error history or fallback replay

#### Scenario: Success overview does not fit
- **WHEN** a valid primary unary result or finish would fit the former unary or frame limit only without its overview
- **THEN** the response SHALL remain successful with the overview attached and a native `gateway` namespace relocated under `nativeMetadata`

#### Scenario: Provider-originated credential echo
- **WHEN** a native message, type or string code echoes a configured server API key
- **THEN** the Gateway SHALL replace exact matches before publishing the summary in execution metadata or event-local nativeError, independently of caller type and operator logger field policy
- **AND** outside the Bedrock-native diagnostic protection, caller-owned BYOK echoes SHALL remain unchanged unless they also match configured keys; status and numeric code SHALL remain unchanged

#### Scenario: Failure enrichment does not fit
- **WHEN** a classified failure would fit the former 64 KiB error limit only without its overview and current summary
- **THEN** the complete failure SHALL be emitted with them and with unchanged classification

#### Scenario: Failure enrichment cannot be encoded
- **WHEN** encoding a classified failure with its optional overview or current summary fails
- **THEN** the fixed base failure SHALL be emitted without a new diagnostic-induced error

#### Scenario: Primary output is invalid
- **WHEN** original metadata, content or usage is invalid
- **THEN** the existing adaptation failure SHALL remain effective without relocation repairing it or another candidate replaying generation

### Requirement: Configured API-key summary protection

The Gateway SHALL protect exact configured API-key values in its produced native failure summaries without filtering arbitrary response content.

#### Scenario: Immutable configured-key policy
- **WHEN** the service constructs its language-model handler
- **THEN** it SHALL supply all resolved configured provider API keys, including unused accounts, and the enabled exporter credential to an immutable summary policy
- **AND** changes to caller-owned configuration slices SHALL NOT change that policy; keys SHALL NOT enter discovery or request-selected catalog identity
- **AND** static Gateway access keys SHALL remain outside this policy, preserving their authentication-owned hash-only storage without retaining raw copies for summary matching

#### Scenario: Configured and BYOK callers receive summaries
- **WHEN** message, type or string code contains an exact configured-key match
- **THEN** every occurrence SHALL be replaced before publishing execution metadata or event-local nativeError, including after successful fallback
- **AND** configured ownership SHALL take precedence over a matching BYOK value; this summary pass SHALL NOT alter unrelated BYOK echoes, numeric code, status, classification or retryability
- **AND** JSON escapes SHALL be handled through ordinary decoding; arbitrary transformed or encoded-secret detection SHALL NOT be implied

#### Scenario: Protection cannot preserve a field or fit the envelope
- **WHEN** a replacement still contains a configured key or protected optional output does not fit
- **THEN** the affected field or optional enrichment SHALL be omitted rather than publishing its unredacted form, without replaying provider work

#### Scenario: Native content remains outside summary protection
- **WHEN** native metadata, generated text or tool output contains the same value
- **THEN** this summary policy SHALL NOT rewrite those values or buffer stream fragments; source errors and independent SDK observers SHALL remain unchanged

## ADDED Requirements

### Requirement: Bedrock protects native diagnostics before observation
Bedrock SHALL protect actual credentials and transport/signing material at the native attempt boundary, before fallback observation and before the shared configured-key summary pass. The shared pass SHALL NOT inventory or match incoming request accounts.

#### Scenario: Authentication or signing failure
- **WHEN** a Bedrock account fails signing or returns an identified AWS authentication error
- **THEN** only safe diagnostic material SHALL reach the caller, attempt observers and capture
- **AND** the failure SHALL preserve applicable classification, retryability and status without becoming a Gateway authentication error or selecting a different credential source
- **AND** cancellation and typed unsupported-request semantics SHALL remain unchanged

#### Scenario: Ordinary error with signing material
- **WHEN** an ordinary Bedrock failure or response diagnostic echoes the selected pair or actual signing values in a failure field, response header, response ID or diagnostic raw chunk
- **THEN** the native boundary SHALL remove the credential or signing material without removing ordinary safe diagnostics or changing native classification
- **AND** unary/setup evidence and committed error events SHALL follow the existing overview/current-error contract, whether operator capture is on or off
- **AND** this protection SHALL be limited to credential-bearing contexts. It SHALL NOT rewrite ordinary application text, tool output, usage or opaque native metadata, including fields with credential-like names, or change direct Anthropic/OpenAI evidence behavior
