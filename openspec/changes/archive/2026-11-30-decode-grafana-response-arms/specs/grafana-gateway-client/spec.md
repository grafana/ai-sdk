## ADDED Requirements

### Requirement: Ordinary typed selected-arm response decoding

The Go client SHALL use standard Go JSON member matching and duplicate-member handling for modeled unary and SSE JSON. It SHALL decode only fields consumed by the selected content, stream event, warning, source or generated-file arm. Required selected fields, supported capabilities, null and presence rules, and bounded protocol failures SHALL remain effective.

#### Scenario: Inactive variant fields are present
- **WHEN** a supported warning, URL/document source or inline/URL file includes fields used only by another variant
- **THEN** the Go client SHALL preserve the selected fields and ignore the other members even if they carry values of the wrong type for the inactive variant

#### Scenario: Case variants occur in a typed response
- **WHEN** a unary result or SSE event has mixed-case members of modeled fields or repeated names that match one field
- **THEN** the Go client SHALL apply ordinary typed Go matching in document order without changing opaque namespace/member spelling or discriminator values

### Requirement: Opaque error parameters

The Go client SHALL NOT require error `param` or interpret its value in HTTP or committed SSE error classification. The client SHALL continue checking the message and registered status/type/code, including the committed SSE status and retryability rules. It SHALL preserve the complete HTTP error envelope and supplied committed SSE `error.data` through the existing error interfaces. The server's output rules are independent.

#### Scenario: Registered error omits or supplies an opaque parameter
- **WHEN** an otherwise valid Gateway error omits `param` or carries any valid JSON value under it
- **THEN** the existing error category, status and retryability SHALL be unchanged and existing envelope and SSE data retention SHALL continue

#### Scenario: Error combination is not registered
- **WHEN** an error has an unregistered status/type/code combination, or the error object, type or code resolves to null under standard Go member matching
- **THEN** the Go client SHALL report a bounded local non-retryable protocol error, without trusting the supplied message or reclassifying the document
