# generated-file-accessors Specification

## Purpose

Read a generated file as bytes, base64 or UTF-8 text, whichever form the provider returned.

## Requirements

### Requirement: GeneratedFile exposes its content in any form

`GeneratedFile` SHALL return its bytes, base64 and UTF-8 text whichever of `Data` or `Base64` is set.

#### Scenario: Base64-only file

- **WHEN** `Text` is called on a file that has only `Base64`
- **THEN** it SHALL return the decoded text
