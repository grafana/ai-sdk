# Spec Delta

## MODIFIED Requirements

### Requirement: Typed Gateway request options
The client SHALL export `GatewayOptions`, a provider option for the `gateway` namespace with `Models`, `Order`, `Only` and `BYOK`. BYOK accounts SHALL expose `APIKey`, `BaseURL`, `Organization` and `Project` for direct accounts, and `AccessKeyID`, `SecretAccessKey` and `Region` for Bedrock accounts. It SHALL NOT expose controls the Gateway refuses. Raw `gateway` options SHALL keep working unchanged.

#### Scenario: Typed and raw options are equivalent
- **WHEN** a call carries `GatewayOptions` with models, order, only and ordered BYOK accounts for two providers
- **THEN** the request body SHALL be semantically equal to the same call with the equivalent raw `gateway` option

#### Scenario: Unset fields are absent
- **WHEN** a `GatewayOptions` field is unset
- **THEN** its member SHALL be absent from the request, and unset BYOK account fields SHALL be absent from their account object

#### Scenario: Explicit empty only is preserved
- **WHEN** `Only` is set to an empty, non-nil list
- **THEN** the request SHALL carry `"only": []`, so the Gateway applies its exclude-every-candidate rule

#### Scenario: Typed Bedrock account projection
- **WHEN** the Go client sends typed Bedrock accounts and the exact-pinned TypeScript Gateway client sends equivalent account options, in unary and streaming modes
- **THEN** both SHALL send the same `bedrock/<model>` header and ordered `providerOptions.gateway.byok.bedrock` array using the canonical field keys `accessKeyId`, `secretAccessKey` and optional `region`
- **AND** unset direct-account fields SHALL be absent on typed Bedrock objects, unset Bedrock fields SHALL be absent on direct objects, and existing valid typed direct-account JSON SHALL be unchanged
- **AND** the Go client SHALL NOT expose a typed Bedrock session token, implement AWS signing or account fallback, or import the Gateway server

#### Scenario: Caller request metadata and logging differ
- **WHEN** a Bedrock BYOK request is carried by either client
- **THEN** caller-owned request metadata SHALL retain the submitted arguments under the existing client contract, and credential-aware automatic logging SHALL NOT expose the Bedrock credential fields or mutate the original metadata
