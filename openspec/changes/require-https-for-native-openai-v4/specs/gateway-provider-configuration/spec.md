# Spec Delta

## MODIFIED Requirements

### Requirement: OpenAI Responses provider configuration
The Gateway command model configuration SHALL accept `providers.<name>` instances with `type: openai`. Each instance SHALL require a non-empty `apiKeyEnv` and SHALL accept an optional `baseURL`. When `baseURL` is empty, OpenAI Responses models SHALL use `https://api.openai.com/v1`. A non-empty `baseURL` SHALL pass the existing credential-free endpoint validation and use HTTPS in every deployment mode.

#### Scenario: OpenAI provider without a base URL
- **WHEN** a `type: openai` provider sets `apiKeyEnv` but no `baseURL`
- **THEN** configuration SHALL load
- **AND** its models SHALL send requests to `https://api.openai.com/v1/responses`

#### Scenario: Plaintext native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets an `http://` base URL, including a loopback URL or an entry in `custom_endpoints`
- **THEN** the Gateway SHALL fail startup before readiness or provider I/O
- **AND** the error SHALL identify `providers.<name>.baseURL` and the HTTPS requirement without echoing the URL or credentials

#### Scenario: Custom HTTPS native OpenAI operator endpoint
- **WHEN** an operator-catalog `type: openai` provider sets a valid HTTPS base URL not in `custom_endpoints`
- **THEN** startup SHALL accept the endpoint and runtime SHALL use the shared model client to reach it without consulting the list

### Requirement: OpenAI Responses shared bounded transport
OpenAI Responses models SHALL use the shared model HTTP client and inherit its redirect rejection, fixed 10-second response-header timeout and fixed 16 MiB decompressed byte bound per non-stream response under gateway-resource-policy, and leave streams to the execution time bounds. No provider-specific transport setting SHALL exist. Gateway SHALL NOT bypass authenticated HTTPS enforcement or certificate verification, including for loopback.

#### Scenario: OpenAI Responses shared bounded transport
- **WHEN** an OpenAI backend redirects, stalls its response headers, exceeds the byte bound in a unary response, or streams more than 16 MiB
- **THEN** the shared client SHALL enforce the same bounds as for every other provider type, and only the long stream SHALL succeed

#### Scenario: Native OpenAI endpoint has an untrusted certificate
- **WHEN** the shared client connects to a native OpenAI HTTPS endpoint with an untrusted certificate
- **THEN** the TLS connection SHALL fail without delivering the authenticated HTTP request
- **AND** the failure SHALL use existing safe provider error handling without disclosing credentials
