## ADDED Requirements

### Requirement: Generated data URLs decode under caller-owned bounds

Generated-file resolution SHALL decode data URLs without interpreting their MIME header. It SHALL unescape payloads and, for a terminal case-insensitive bare `;base64` marker, accept standard padded or unpadded base64. Decoded files SHALL be capped at 2 GiB. Before unescaping, the encoded payload SHALL be capped at three times the decoded limit for literal bytes, or four times the decoded limit plus four bytes for base64.

#### Scenario: Generated data URL exceeds its limit

- **WHEN** either the encoded payload or decoded body exceeds its applicable limit
- **THEN** resolution SHALL fail without returning the file
