## MODIFIED Requirements

### Requirement: Ambiguous file data fails closed

Shared validation SHALL reject unselected data, conflicting arms or bytes/base64 forms and malformed references. References SHALL be string-value objects without reserved `type`; empty objects SHALL remain structurally valid. Explicit selection plus its payload SHALL count as one arm. Marshaling/native conversion SHALL NOT choose a populated field over conflicting selection. Local provider JSON decoding SHALL use the tagged union.

#### Scenario: Selected empty text conflicts with a URL
- **WHEN** a caller selects empty text and then adds a URL payload
- **THEN** validation and marshaling SHALL fail, and direct provider calls SHALL issue zero external provider requests

#### Scenario: Invalid provider reference
- **WHEN** a reference is null, malformed JSON, a non-object, contains non-string values, or contains the reserved `type` member
- **THEN** validation SHALL fail before external provider I/O

#### Scenario: Empty reference lacks the selected provider
- **WHEN** a structurally valid reference lacks an identifier required by the selected native provider
- **THEN** the converter SHALL apply the pinned provider's missing-reference behavior rather than reinterpret it as another file arm

### Requirement: Tagged file decoding retains conflict detection

SDK tagged decoding SHALL reject other-arm members of the current tagged union, including empty or null values, before discarding them. This focused check SHALL NOT require Gateway schemas.

#### Scenario: Tagged file decoding retains conflict detection
- **WHEN** a tagged text payload also contains an empty URL member
- **THEN** SDK decoding SHALL reject the conflict before discarding it, without importing Gateway schemas
