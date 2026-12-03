# Spec Delta

## MODIFIED Requirements

### Requirement: Typed Gateway request options
The client SHALL export `GatewayOptions`, a provider option for the `gateway` namespace with `Models`, `Order`, `Only` and `BYOK`. BYOK accounts SHALL expose `APIKey`, `BaseURL`, `Organization` and `Project` for direct accounts and `Project`, `Location` and typed `GoogleCredentials` (`ClientEmail`, `PrivateKey`) for Vertex accounts. It SHALL NOT expose controls the Gateway refuses. Raw `gateway` options SHALL keep working unchanged.

#### Scenario: Typed and raw options are equivalent
- **WHEN** a call carries `GatewayOptions` with models, order, only and ordered BYOK accounts for two providers
- **THEN** the request body SHALL be semantically equal to the same call with the equivalent raw `gateway` option

#### Scenario: Unset fields are absent
- **WHEN** a `GatewayOptions` field is unset
- **THEN** its member SHALL be absent from the request, and unset BYOK account fields SHALL be absent from their account object

#### Scenario: Explicit empty only is preserved
- **WHEN** `Only` is set to an empty, non-nil list
- **THEN** the request SHALL carry `"only": []`, so the Gateway applies its exclude-every-candidate rule

#### Scenario: Typed Vertex accounts match the pinned client
- **WHEN** the typed Go client and pinned TypeScript client send equivalent mixed-provider BYOK requests with ordered Vertex accounts in unary and streaming modes
- **THEN** both captures SHALL preserve the `vertex/anthropic/<model>` selector in the existing model header and the same `providerOptions.gateway.byok.vertex` array of `project`, `location` and `googleCredentials: { clientEmail, privateKey }` objects in account order
- **AND** unset direct-account fields SHALL NOT appear on those Vertex objects and unset Vertex fields SHALL NOT appear on direct Anthropic or OpenAI objects
- **AND** existing valid typed direct-account JSON SHALL be unchanged, and the Apache-licensed client SHALL NOT import the Gateway server
- **AND** no client-side OAuth, account selection, or extra Gateway request SHALL be introduced; local request metadata SHALL remain caller-owned
