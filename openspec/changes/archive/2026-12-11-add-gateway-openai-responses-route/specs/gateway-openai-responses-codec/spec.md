## MODIFIED Requirements

### Requirement: Responses codec handler
The package SHALL expose a handler for exactly `POST /v1/responses` with a JSON content type, built over the host execution runtime. The Gateway route table SHALL mount it on the namespace and catalog Responses routes, and the package SHALL expose a host error writer for refused callers.

#### Scenario: Handler route boundary
- **WHEN** the handler receives another path, a query string, another method or a non-JSON body
- **THEN** it SHALL respond with the fixed `404`, `405` or `415` document
