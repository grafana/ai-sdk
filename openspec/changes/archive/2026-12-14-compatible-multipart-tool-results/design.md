# Design

## Context

Both request paths use the same Chat prompt converter. The pinned compatible adapter opts in at model creation and reuses its native content mapping for both user files and multipart tool results. It now supports provider-scoped file references and inline text files.

## Goals / Non-Goals

Match the pinned tool-message wire format without changing user-message conversion, response parsing, or Gateway configuration. Do not infer support from the model ID.

## Decisions

- Use a boolean model constructor option, not a per-call provider option or request transform. Only the multipart output branch changes when enabled; default string serialization and protected top-level request fields remain as they are.
- Share native file encoding while keeping tool files on the direct converter path: the Go adapter's user-prompt data URL normalization does not reinterpret tool-result URLs. For inline tool files with an incomplete media type, match the pinned subtype signatures with bounded prefix reads without changing the existing user-file detector. Pass compatible extensions through the existing opaque metadata mechanism.
- Generate unary and stream request snapshots from the pinned TypeScript package using a recording transport without a provider connection. Failures assert that no request was built. Do not add or rewrite any provider-response fixtures.

## Risks / Trade-offs

- Server support varies by modality and representation: the opt-in remains disabled and offline snapshots do not claim live acceptance.
- The request converters consume typed file data, not identical language representations: Go retains its existing tagged union validation and accepts file URLs as strings, while TypeScript takes URL objects.

## Migration Plan

No rollout is required. Consumers with compatible servers can opt in per model and revert by disabling the option.
