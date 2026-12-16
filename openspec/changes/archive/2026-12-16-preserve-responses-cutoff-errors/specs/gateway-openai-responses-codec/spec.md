# Spec Delta

## MODIFIED Requirements

### Requirement: Responses failure mapping
A tool call whose arguments are not a JSON object SHALL fail the response, including under a length or content-filter finish. Failures SHALL use a fixed mapping from `execution.Category` to an HTTP status and an error code with a fixed message. A failure before the stream starts SHALL be an HTTP error document. A failure after `response.created` SHALL be a `response.failed` event whose `response.error` carries the code. Provider error text SHALL NOT appear in any body or event.

#### Scenario: Category mapping
- **WHEN** the runtime classifies a failure
- **THEN** the status and code SHALL be:
  - invalid request, BYOK credentials, BYOK selector and gateway control: `400` `invalid_request`
  - permission: `403` `permission_denied`
  - model not found: `404` `model_not_found`
  - failed dependency and catalog configuration: `424` `failed_dependency`
  - rate limit: `429` `rate_limit_exceeded`
  - cancellation: `499` `canceled`
  - upstream and provider stream: `502` `upstream_error`
  - overload and unavailable: `503` `unavailable`
  - timeout: `504` `timeout`
  - internal and anything else: `500` `internal_error`

#### Scenario: Provider error text is withheld
- **WHEN** a provider fails with a message that names a secret
- **THEN** no response body or event SHALL contain that message

#### Scenario: Invalid provider output
- **WHEN** a provider calls an undeclared tool, breaks a strict tool schema or ends without a finish
- **THEN** a stream SHALL end in `response.failed` with `upstream_error` and a unary call SHALL respond `502` `upstream_error`

#### Scenario: Runtime lifecycle violation
- **WHEN** the runtime refuses a stream part that breaks an output lifecycle rule, such as a finish while text is open
- **THEN** the stream SHALL end in `response.failed` with the code for the runtime's category, `internal_error`

#### Scenario: Interrupted provider finish
- **WHEN** the provider emits an otherwise valid `interrupted` finish, with or without open content blocks
- **THEN** the codec SHALL retain emitted partial output and end in one `response.failed` with `upstream_error`, not `response.completed` or `response.incomplete`
- **AND** an inspection denial SHALL still produce its permission failure, and a malformed interrupted finish SHALL still produce `internal_error`
