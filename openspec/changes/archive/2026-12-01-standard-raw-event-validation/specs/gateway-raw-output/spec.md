## MODIFIED Requirements

### Requirement: Raw stream events

When a streaming request set `includeRawChunks` to true, the handler SHALL write each valid `PartRaw` JSON value as `{"type":"raw","rawValue":<value>}` in provider order, after credential projection. The handler SHALL drop values with invalid JSON syntax, invalid UTF-8, unpaired escaped surrogates, or an object that repeats a member name after unescaping. Dropped raw parts SHALL NOT end the stream.

#### Scenario: Requested raw parts stream in order
- **WHEN** the adapter emits raw parts between normalized parts and the caller requested raw output
- **THEN** both the registered TypeScript client and the Go client SHALL receive the raw values in the same position relative to normalized parts

#### Scenario: Raw part without a usable value
- **WHEN** the adapter emits a raw value that is not absent, empty, or whitespace-only and has invalid JSON syntax, invalid UTF-8, an unpaired escaped surrogate, or a duplicate member name after unescaping
- **THEN** the handler SHALL drop it and continue the stream
