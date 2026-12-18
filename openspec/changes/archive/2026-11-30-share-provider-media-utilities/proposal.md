## Why

Bedrock Converse duplicates media signature matching, while Bedrock and Anthropic each implement ECMAScript prefill trimming. Shared primitives reduce drift, but sharing detection or prompt policy would change which files are accepted or what text is sent.

## What Changes

- Share byte-prefix matching and signature definitions, retaining Bedrock's existing sniffing scope, bounded base64 handling, request mappings, and rejection paths.
- Share ECMAScript trimming without changing which text blocks each provider trims, omits, or retains.
- Cover the existing boundary with synthetic request tests. Data URL parsing and existing upstream parity gaps are out of scope.

## Capabilities

### Modified Capabilities

- `bedrock-provider`: Make the existing sniffing and trimming boundaries explicit. No caller-visible behavior changes.

## Impact

Internal helpers and the Bedrock Converse and Anthropic request adapters. No public API, module dependency, or conformance fixture changes.
