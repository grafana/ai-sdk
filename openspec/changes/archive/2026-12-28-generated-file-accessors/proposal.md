## Why

Callers must check `Data` and `Base64` and decode by hand to read a generated file. Closes #1378.

## What Changes

- Add `Bytes`, `Base64String` and `Text` accessors to `GeneratedFile`.

## Capabilities

### New Capabilities

- `generated-file-accessors`: Add `Bytes`, `Base64String` and `Text` accessors to `GeneratedFile`.

## Impact

New methods only. Fields and JSON output are unchanged.
