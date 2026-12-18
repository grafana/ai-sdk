# openai-compatible-file-data-urls Specification

## Purpose

Define how the OpenAI-compatible Chat adapter forwards or inlines data URLs in native file requests.

## Requirements

### Requirement: Compatible Chat routes data URLs by encoding and wire representation

For user file parts, the adapter SHALL split data URLs at the first comma, require a media type and non-blank payload, and route on the first media token. It SHALL forward image URLs verbatim after existing subtype checks. For inline text, supported audio and PDF, a bare terminal `;base64` (case-insensitive) denotes base64; other payloads SHALL be unescaped as literal bytes or rejected for malformed escapes. Marked payloads SHALL retain legacy raw base64 handling if unescaping fails.

#### Scenario: Percent text does not become base64

- **WHEN** a text file URL is `data:text/plain;base64=no,SGVsbG8=`
- **THEN** native Chat text SHALL be `SGVsbG8=`, not `Hello`
- **AND** this intentionally differs from the upstream prompt conversion, which assumes base64

#### Scenario: Percent PDF becomes base64 file data

- **WHEN** the URL is `data:application/pdf,%25PDF-1.4`
- **THEN** native Chat file data SHALL be `data:application/pdf;base64,JVBERi0xLjQ=`
- **AND** Go intentionally handles data URLs for audio and PDF, whereas the upstream adapter rejects those URL arms directly

#### Scenario: Image URL data is not re-encoded

- **WHEN** the URL is `data:image/svg+xml;charset=utf-8,%3Csvg%3E`
- **THEN** native Chat image data SHALL carry the original URL including parameters and escapes

#### Scenario: Incomplete image subtype uses the decoded signature

- **WHEN** the data URL header identifies `image` or `image/*` without a concrete subtype
- **THEN** detection SHALL inspect a bounded, percent-unescaped payload prefix and base64-decode it only for a terminal bare `;base64` marker
- **AND** only a detected image signature SHALL allow forwarding the original URL
- **AND** this intentionally differs from direct upstream Chat URL forwarding, which does not sniff, and upstream UI prompt conversion, which assumes base64

#### Scenario: Ordinary audio and PDF URLs remain unsupported

- **WHEN** a file supplies an ordinary audio or PDF URL instead of a data URL
- **THEN** conversion SHALL fail without a request
