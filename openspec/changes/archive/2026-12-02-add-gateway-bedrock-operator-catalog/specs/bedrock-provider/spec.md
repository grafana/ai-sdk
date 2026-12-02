# Spec Delta

## MODIFIED Requirements

### Requirement: AWS authentication

Without a bearer token, or when explicitly configured for SigV4 only, the provider SHALL SigV4-sign outbound POST requests with bodies using configured `aws.CredentialsProvider` credentials or the AWS SDK v2 default chain. Bodyless or non-POST requests MUST be unsigned. Per request, `WithSigningService` SHALL override host inference: `bedrock-mantle.<region>.api.aws` selects `bedrock-mantle`; other hosts select `bedrock`. Service resolution MUST NOT affect bearer authentication.

#### Scenario: Default credential chain

- **WHEN** the consumer constructs the provider without `WithCredentials` or `WithBearerToken` and no bearer token is selected
- **THEN** the provider uses AWS SDK v2's default credential resolution (env vars, shared config, EC2/IRSA, etc.) at request time

#### Scenario: Explicit credentials provider

- **WHEN** the consumer passes `WithCredentials(cp)` where `cp` is an `aws.CredentialsProvider` and SigV4 is selected
- **THEN** the provider signs requests using credentials returned by `cp.Retrieve(ctx)` for the configured region

#### Scenario: Bearer token via environment

- **WHEN** the env var `AWS_BEARER_TOKEN_BEDROCK` is set and neither `WithBearerToken` nor SigV4-only mode is used
- **THEN** the provider sends `Authorization: Bearer <env value>` and skips SigV4

#### Scenario: Explicit SigV4 is not displaced by bearer credentials

- **WHEN** a consumer opts into SigV4-only mode and bearer credentials are present, whether ambient or explicitly supplied
- **THEN** the provider uses SigV4 independent of bearer settings or constructor option order
- **AND** if the signing credentials are unavailable, it fails without trying bearer authentication

#### Scenario: SigV4 service and region

- **WHEN** the provider signs a request for the default Bedrock Runtime endpoint in region `us-east-1` without a signing-service override
- **THEN** the signature uses service name `bedrock` and the configured region

#### Scenario: Mantle endpoint infers bedrock-mantle service

- **WHEN** `WithBaseURL` targets a Bedrock Mantle host (`bedrock-mantle.<region>.api.aws`) and no signing-service override is configured
- **THEN** the signature uses service name `bedrock-mantle` and the configured region

#### Scenario: Explicit signing service overrides host inference

- **WHEN** a signing-service override is configured via `WithSigningService`
- **THEN** the signature uses the overriding service name even when the endpoint host would otherwise infer a different service (for example, a Mantle host forced to `bedrock`, or a non-Mantle proxy host forced to `bedrock-mantle`)
