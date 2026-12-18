## ADDED Requirements

### Requirement: User UI data URLs retain their encoding boundary

With no provider reference, conversion SHALL inline only user file URLs with literal lowercase `data:`, a nonempty header and literal terminal `;base64` before the first comma. It SHALL unescape valid payload escapes without validating base64, retaining raw payload on unescape error. An empty inline payload SHALL select empty data. Header media type and parameters SHALL replace only absent or `image/*` media type. All other user URLs SHALL remain verbatim URL data.

#### Scenario: Marker in percent payload is not part of the header

- **WHEN** the file URL is `data:text/plain,text;base64,SGVsbG8=`
- **THEN** the provider file SHALL carry the original URL rather than base64 data

#### Scenario: Inline escaped base64 preserves declared type

- **WHEN** a user file declares `image/jpeg` and holds `data:image/png;base64,YQ%3D%3D`
- **THEN** the provider file SHALL carry base64 `YQ==` with media type `image/jpeg`
