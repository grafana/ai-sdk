# provider-credential-resolution Specification

## Purpose

Let long-lived provider models authenticate attempts with current credentials supplied explicitly by the application.

## Requirements

### Requirement: Resolve explicit credential sources per attempt

OpenAI Responses, OpenAI-compatible Chat Completions, Bedrock Converse, and direct Anthropic SHALL allow explicit credential callbacks. The selected callback SHALL receive the attempt context once per generate or stream attempt, including retries, without model-level caching. Existing static authentication APIs SHALL remain unchanged.

#### Scenario: Credentials rotate on the same model
- **WHEN** two calls to one model need authentication or the provider retries an attempt
- **THEN** each attempt resolves a fresh value and authenticates using the result of that attempt

#### Scenario: Configured headers include a different Authorization value
- **WHEN** a model uses a credential callback and receives a configured or per-call Authorization header
- **THEN** the selected callback's value SHALL own authorization in the request built from configured and per-call header options; ordinary header precedence SHALL remain unchanged
- **AND** caller-supplied raw SDK middleware and HTTP clients MAY still modify that request as part of their own transport behavior

#### Scenario: Bedrock SigV4-only mode
- **WHEN** the caller configures both SigV4-only mode and a bearer callback
- **THEN** the request SHALL use SigV4 and the callback SHALL NOT run

#### Scenario: Explicit direct Anthropic bearer authentication
- **WHEN** the caller chooses the direct Anthropic bearer constructor
- **THEN** the provider SHALL prepare a request with the resolved bearer token and without an API-key header, ambient configuration fallback, or an automatically added OAuth beta, before any caller-owned transport changes

### Requirement: Reject unavailable credentials before provider I/O

A selected source that fails or returns an empty or whitespace-only credential SHALL fail before invoking provider transport for that attempt. The resolution error itself SHALL be non-retryable and neither print nor serialize a credential or callback error text. The provider adapter SHALL wrap the original callback error for in-process inspection. This requirement does not change diagnostics retained from a response to an earlier, sent attempt.

#### Scenario: Failure after a retryable response
- **WHEN** an attempt gets a retryable response and the credential source fails on the next attempt
- **THEN** the failure ends the call without a second provider request, further credential resolution, or fallback authentication

#### Scenario: Caller cancels during credential resolution
- **WHEN** the caller's context is canceled during an attempt and the credential callback fails
- **THEN** the adapter SHALL still preserve the callback error on its direct return; core orchestration SHALL retain its existing precedence for caller cancellation
