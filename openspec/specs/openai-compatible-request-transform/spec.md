# openai-compatible-request-transform Specification

## Purpose
Define request reasoning conversion, backward-compatible request transformation, and per-call warning reporting for OpenAI-compatible generation and streaming calls.

## Requirements

### Requirement: Reasoning effort in the converted request

For generation and streaming, a non-empty `OpenAIOptions.ReasoningEffort` SHALL be written unchanged to `reasoning_effort`, taking precedence over `CallOptions.Reasoning`. Without a non-empty override, request conversion SHALL write any non-default top-level reasoning value unchanged, including `none`, and SHALL omit the field for provider-default reasoning. These rules apply before any configured request transform.

#### Scenario: Explicitly disabled reasoning

- **WHEN** a call sets top-level reasoning to `none` and does not set a provider effort override
- **THEN** the converted request SHALL contain `"reasoning_effort": "none"`

#### Scenario: Provider effort override

- **WHEN** a call sets top-level reasoning to `none` and sets provider effort to `high`
- **THEN** the converted request SHALL contain `"reasoning_effort": "high"`

#### Scenario: Provider default

- **WHEN** top-level reasoning is unset or provider default and no provider effort override is set
- **THEN** the converted request SHALL omit `reasoning_effort`

### Requirement: Warning-aware request transformation

The OpenAI-compatible provider SHALL offer an optional callback that receives the completed request body and current call's warnings, and returns a transformed body, complete warning slice and error. The callback SHALL run after request conversion and streaming-field insertion for both generation and streaming. The returned body SHALL be serialized identically for HTTP and request metadata. A transform error or nil returned body SHALL fail before HTTP transport.

#### Scenario: Body replacement and warning extension

- **WHEN** a callback replaces the request body and appends a compatibility warning to existing conversion warnings
- **THEN** generation SHALL return the complete warning slice and streaming SHALL emit it in stream-start
- **AND** HTTP body and request metadata SHALL contain the same transformed JSON

#### Scenario: Core consumers

- **WHEN** core GenerateText or StreamText uses a model with a warning-aware callback
- **THEN** its collected warnings and step warnings SHALL include the callback's warnings

#### Scenario: Rejected transformation

- **WHEN** the callback returns an error or a nil body
- **THEN** generation and streaming SHALL return an error before sending an HTTP request

### Requirement: Backward-compatible transform configuration

The existing body/error transform option SHALL preserve its signature, body rewriting and error semantics, and SHALL retain conversion warnings. Both transform options SHALL configure the same callback slot: the last supplied option SHALL win, and a nil callback SHALL disable transformation.

#### Scenario: Existing callers

- **WHEN** a caller configures only the existing transform option
- **THEN** its body rewrite SHALL apply and the call's conversion warnings SHALL remain intact

#### Scenario: Option replacement and disabling

- **WHEN** multiple transform options are supplied
- **THEN** only the final transform SHALL run, or no transform SHALL run if that final callback is nil

### Requirement: Per-call transform state

The provider SHALL create request bodies and conversion-warning slices per call and SHALL NOT store callback warnings on the model. Callbacks SHALL be documented as potentially concurrent, with synchronization of their own captured mutable state the caller's responsibility.

#### Scenario: Reused model

- **WHEN** sequential or concurrent calls use the same model and append distinct call-specific warnings
- **THEN** each result SHALL contain only its own call's conversion and transform warnings

### Requirement: Prompt extension fields retain opaque JSON values

Before any request transform, forwarded `openaiCompatible` prompt options SHALL retain JSON numbers without floating-point conversion and decode duplicate object members as last-member-wins. Forwarded extension members SHALL override same-name built-in members, except that generated thought-signature `extra_content` SHALL replace the extension's entire `extra_content` value.

#### Scenario: Raw numeric extension and tool-call collisions

- **WHEN** prompt extensions contain the nested integer `9007199254740993`, a tool-call `id`, and an extension `extra_content` alongside a typed thought signature
- **THEN** the native request SHALL preserve the integer, emit the extension's `id`, and use the generated tool-call `extra_content`.
