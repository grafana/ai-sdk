# prompt-warnings Specification

## Purpose

Expose deprecated prompt content to applications through the existing generation and streaming warning surfaces.

## Requirements

### Requirement: Legacy typed tool content warnings
Generation and streaming SHALL report one deprecated warning per typed file-data, file-url or file-reference tool-result item, in prompt order, using the registered upstream setting and message. Assistant and tool messages SHALL both participate. Canonical file, text and custom content SHALL NOT produce deprecation warnings.

#### Scenario: File data followed by provider warning
- **WHEN** a step prompt contains one file-data tool result and the provider returns a warning
- **THEN** step warnings SHALL contain the upstream file-data deprecation followed by the provider warning

#### Scenario: Repeated items and model steps
- **WHEN** the effective prompt contains two legacy items on each of two model steps
- **THEN** each step SHALL contain two deprecation warnings, and retries SHALL NOT multiply them

### Requirement: Legacy aliases retain canonical file behavior
Core model calls SHALL normalize the three supported typed aliases to file content without mutating caller messages or changing their canonical JSON serialization. A file-url without a media type SHALL infer the registered upstream URL-extension type or application/octet-stream and explain that inference in the warning.

#### Scenario: URL inference and caller isolation
- **WHEN** a file-url has a PNG URL and no media type
- **THEN** the model SHALL receive a file with image/png, the warning SHALL describe the inferred type, and the caller's original value SHALL remain unchanged

#### Scenario: Reference and inline data serialization
- **WHEN** typed file-reference and file-data values are serialized before and after a call
- **THEN** both serializations SHALL use the unchanged canonical file representation

### Requirement: Streaming warning visibility
StreamStartStep SHALL carry the same ordered prompt and provider warnings as its step, including when a provider omits stream-start. Warnings SHALL remain absent from UI start-step chunks.

#### Scenario: Provider omits stream-start
- **WHEN** a provider emits content and finish without stream-start for a prompt containing file-data
- **THEN** one StreamStartStep SHALL precede the content and carry the prompt warning

### Requirement: Existing legacy support boundaries remain explicit
Tool-result JSON decoding SHALL retain the V4 contract. Legacy user image and tool-result image/ID forms SHALL NOT gain support. The parity manifest SHALL identify these limits and the absent Agent default-step-limit diagnostic. No global logger or onWarning callback SHALL be introduced.

#### Scenario: Rejected legacy JSON
- **WHEN** a caller decodes file-data, file-url, file-reference, file-id or an image-* tool-result JSON value
- **THEN** decoding SHALL still reject the unsupported legacy discriminator
