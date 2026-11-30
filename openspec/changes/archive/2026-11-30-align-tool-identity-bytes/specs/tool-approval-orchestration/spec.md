## ADDED Requirements

### Requirement: Local approval signatures bind the original Go input digest

Local approval signing SHALL use HMAC-SHA-256 over the compact v1 JSON tuple of domain, identity and Go input digest, with ECMAScript string escaping for Unicode scalar values. Signatures SHALL use unpadded URL-safe Base64. Verification SHALL NOT try a second input digest or the former faulty tuple encoding. It SHALL permit the legacy newline-joined payload with the same Go digest only when no identity field contains a newline.

#### Scenario: A tuple contains a backslash-u sequence

- **WHEN** a v1 approval identity contains literal backslash-u2028 or backslash-u2029
- **THEN** the tuple SHALL preserve that text distinctly from an actual Unicode separator
- **AND** a previously issued signature over the faulty encoding SHALL NOT verify

#### Scenario: The approved numeric spelling changes

- **WHEN** a local approval has been signed over a Go input with a number in the decoded value
- **THEN** verification SHALL NOT accept a different lexeme for that number
- **AND** digits in discarded duplicate members SHALL NOT be part of the digest

#### Scenario: A legacy signature is submitted

- **WHEN** a legacy signature binds the matching input and delimiter-free identity fields
- **THEN** it SHALL remain verifiable
- **AND** a legacy signature for a newline-bearing identity field SHALL NOT verify
