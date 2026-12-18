# Spec Delta

## MODIFIED Requirements

### Requirement: OpenAI Responses shared bounded transport
OpenAI Responses models SHALL use the shared model HTTP client and inherit its redirect rejection, streaming-only response-header timeout and non-streamed response size limit under gateway-resource-policy. No provider-specific transport setting SHALL exist. Gateway SHALL NOT bypass authenticated HTTPS enforcement or certificate verification, including for loopback.

#### Scenario: OpenAI Responses shared bounded transport
- **WHEN** an OpenAI backend redirects, stalls its response headers during streaming setup, exceeds the byte bound in a unary response, or streams more than 16 MiB
- **THEN** the shared client SHALL enforce the same bounds as for every other provider type, and only the long stream SHALL succeed

#### Scenario: Native OpenAI endpoint has an untrusted certificate
- **WHEN** the shared client connects to a native OpenAI HTTPS endpoint with an untrusted certificate
- **THEN** the TLS connection SHALL fail without delivering the authenticated HTTP request
- **AND** the failure SHALL use existing safe provider error handling without disclosing credentials

### Requirement: Compatible shared bounded transport
The compatible model HTTP client SHALL be the shared model HTTP client used for every provider type, so compatible backends inherit redirect rejection, streaming-only response-header timeout and non-streamed response size limit under gateway-resource-policy. No provider-specific transport setting SHALL be added.

#### Scenario: Compatible shared bounded transport
- **WHEN** a compatible backend redirects, exceeds the byte bound in a unary response, stalls response headers during streaming setup, or streams more than 16 MiB
- **THEN** the shared client SHALL enforce the same bounds without provider-specific settings, and only the long stream SHALL succeed
