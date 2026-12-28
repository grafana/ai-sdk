# anthropic-vertex-labels Specification

## Purpose

This capability forwards billing attribution labels for Vertex Anthropic requests as the `x-vertex-ai-labels` header.

## Requirements

### Requirement: Vertex labels are sent as a request header

For a Vertex Anthropic model, the provider SHALL send `providerOptions.vertex.labels` as `x-vertex-ai-labels`, base64-encoded UTF-8 JSON, unless the call headers set it.

#### Scenario: Labels set

- **WHEN** a call sets labels
- **THEN** the request SHALL carry the encoded header
