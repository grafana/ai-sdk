# OpenAI-compatible Multipart Tool Results

## Purpose

Allow compatible Chat servers that understand native tool content to receive structured tool results with media.

## ADDED Requirements

### Requirement: Configure multipart tool content at model construction

The provider SHALL support a model-level multipart tool-content opt-in for both generation and streaming. By default and when disabled, tool content arrays SHALL be sent as JSON strings. The setting SHALL NOT change scalar, error, or denied output handling.

#### Scenario: Opt-in applies only to multipart content

- **WHEN** the opt-in is enabled and the prompt contains multipart, text, JSON, error, and denied tool results
- **THEN** before applying prompt extensions, only multipart results SHALL have array content, including empty arrays
- **AND** each tool message SHALL use its original tool-call ID

#### Scenario: Request options cannot replace converted messages

- **WHEN** a raw per-call provider option supplies messages, tools, tool choice, or streaming controls
- **THEN** the adapter SHALL retain existing request field protection and SHALL convert tool content using the model's setting

### Requirement: Convert ordered native multipart content

When enabled, the adapter SHALL preserve content order and forward native text, image, video, supported audio, PDF and provider file references. Compatible prompt extensions SHALL be applied after conversion and override generated fields at the result or part level, independently of top-level request field protection.

#### Scenario: Native file representations

- **WHEN** a multipart result contains a file reference, an inline PDF, and image or video bytes or URLs
- **THEN** the adapter SHALL select the exact configured reference namespace and emit `file.file_id`, put PDF bytes in `file.file_data`, and emit image and video parts with the supplied URL string verbatim or a base64 data URI
- **AND** referenced files SHALL not be fetched or re-encoded

#### Scenario: Text and audio file representations

- **WHEN** a result contains text files or inline WAV or MP3 audio
- **THEN** text files SHALL emit Chat text containing inline or decoded text or the supplied URL string verbatim, without the normalization performed by an upstream URL object
- **AND** audio SHALL emit `input_audio` with base64 data and the compatible format

### Requirement: Reject unsupported multipart content before transport

When enabled, the adapter SHALL fail conversion without sending a request for custom content parts, unsupported file media or representations, or references without a configured provider ID.

#### Scenario: Unsupported file forms

- **WHEN** the enabled converter encounters an audio or PDF URL, a non-text inline text file, or a reference for another provider only
- **THEN** generation and streaming SHALL fail before HTTP I/O

#### Scenario: Disabled option still serializes opaque content

- **WHEN** the model is not opted in and valid structured tool content contains a custom part or a valid file arm that has no native Chat representation
- **THEN** the adapter SHALL serialize the original array as a string instead of rejecting it as unsupported
