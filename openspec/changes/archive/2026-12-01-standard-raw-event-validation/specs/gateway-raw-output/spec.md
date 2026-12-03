## MODIFIED Requirements

### Requirement: Raw stream events

For streams with `includeRawChunks` set to true, the handler SHALL trim surrounding whitespace before validating raw values. It SHALL write each valid `PartRaw` value as `{"type":"raw","rawValue":<value>}` in provider order after credential projection. It SHALL drop a nonempty trimmed value with invalid JSON syntax, invalid UTF-8, unpaired escaped surrogates, or duplicate member names after unescaping, without ending the stream.

#### Scenario: Requested raw parts stream in order
- **WHEN** the adapter emits raw parts between normalized parts and the caller requested raw output
- **THEN** both the registered TypeScript client and the Go client SHALL receive the raw values in the same position relative to normalized parts

#### Scenario: Raw part without a usable value
- **WHEN** the raw value is nonempty after trimming surrounding whitespace and has invalid JSON syntax, invalid UTF-8, an unpaired escaped surrogate, or a duplicate member name after unescaping
- **THEN** the handler SHALL drop it and continue the stream
