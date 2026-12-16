# Design

## Context

A cutoff may now carry an explicit interrupted provider finish and leave blocks open. Native Responses previously classified that clean close as upstream failure.

## Goals / Non-Goals

Keep the upstream failure projection without changing valid native completions or relaxing validation of unrelated provider output.

## Decisions

Responses uses the existing interruption-aware stream validation. Validation and response inspection precede the codec; an accepted interruption reaches the existing upstream failure encoder directly. ProviderWire forwards the interrupted finish as before. No synthetic item completion is added.

## Risks / Trade-offs

SDKs still receive a failed native response for this cutoff. They do not receive a successful completion with unfinished output.
