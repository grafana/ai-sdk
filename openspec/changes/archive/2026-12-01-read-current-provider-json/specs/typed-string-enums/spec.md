## MODIFIED Requirements

### Requirement: ToolResultContentType typed string enum

The provider package SHALL define typed string `ToolResultContentType` with canonical `ToolContentText` ("text"), `ToolContentFile` ("file") and `ToolContentCustom` ("custom"). `ToolResultContentValue.Type` SHALL use it and files SHALL carry `Data *DataContent` using the V4 tagged union. The existing Go constants `ToolContentFileData`, `ToolContentFileURL` and `ToolContentFileReference` SHALL remain available for Go values, not as supported JSON discriminators.

#### Scenario: ToolResultContentValue uses typed constant
- **WHEN** a test constructs a canonical file content value
- **THEN** it SHALL use `ToolContentFile` instead of the bare string `"file"`

#### Scenario: Existing Go constants marshal as canonical files
- **WHEN** a Go file content value with valid tagged data uses `ToolContentFileData`, `ToolContentFileURL`, or `ToolContentFileReference`
- **THEN** marshaling SHALL emit the canonical `"file"` discriminator
