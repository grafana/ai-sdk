## Why

There is no way to apply middleware to every language model of one provider. Closes #1275.

## What Changes

- Add `registry.WrapProvider`.

## Capabilities

### New Capabilities

- `registry-provider-middleware`: Add `registry.WrapProvider`.

## Impact

New function only. Language models only.
