## MODIFIED Requirements

### Requirement: ToolResultContentValue expanded types

`ToolResultContentValue.Type` SHALL support "text", "file" and "custom". Files SHALL require `Data *DataContent` and `MediaType`, with optional `Filename *string`; data SHALL use V4 tagged inline data, URL, reference and inline-text arms. Custom provider-specific content SHALL contain only Type and ProviderOptions. Images SHALL use "file" with an image media type (e.g. image/png).

#### Scenario: inline file data content value
- **WHEN** a `ToolResultContentValue` is constructed with `Type: "file"`, `Data: &DataContent{Base64: "<base64>"}`, `MediaType: "application/pdf"`, and `Filename` pointing to `"report.pdf"`
- **THEN** it SHALL marshal with `type: "file"` and `data: {type: "data", data: "<base64>"}`

#### Scenario: image content value uses file
- **WHEN** a `ToolResultContentValue` holds image content with `Type: "file"`, base64 `DataContent`, and `MediaType: "image/png"`
- **THEN** the tagged data and media type SHALL be preserved

#### Scenario: file URL content value
- **WHEN** a `ToolResultContentValue` is constructed with `Type: "file"` and `Data: &DataContent{URL: "https://example.com/file.pdf"}`
- **THEN** the URL SHALL serialize through the tagged data union

#### Scenario: file provider-reference content value
- **WHEN** a `ToolResultContentValue` is constructed with `Type: "file"` and `Data.Reference` containing `{"openai":"file-abc123"}`
- **THEN** the reference SHALL serialize through the tagged data union

#### Scenario: custom content value
- **WHEN** a `ToolResultContentValue` is constructed with `Type: "custom"` and `ProviderOptions` containing provider-specific data
- **THEN** only the Type and ProviderOptions fields SHALL be present in the marshaled output

#### Scenario: Empty filename and empty selected payload
- **WHEN** a tool-result file carries explicitly selected empty text or data and a present empty filename
- **THEN** JSON round-trip and input conversion SHALL preserve both selections, distinct from an absent filename or unselected data

## REMOVED Requirements

### Requirement: Legacy tool-result file discriminator normalization
**Reason**: Neither current client writes the flat file variants. The supported form is `file` with tagged `data`.
