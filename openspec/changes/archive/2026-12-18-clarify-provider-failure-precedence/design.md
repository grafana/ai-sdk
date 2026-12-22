# Design

## Context

A provider error may remain pending because a later finish can recover it. A local error while processing a part is distinct from a provider event marked fatal.

## Decisions

- Keep the existing outcome order: locked provider error, fatal stream error, native failed finish with a pending error, then pending provider error.
- Only lock the pending error when a local part-processing error follows an unrecovered finish and no lock, fatal error, or native failure already exists. Without that confirmation, a local part-processing error fails immediately.
- Test the precedence without changing production behavior. The pinned upstream stream contract has no matching Go result error accessor or fatal/native dispositions, so this ordering is a Go lifecycle contract.
