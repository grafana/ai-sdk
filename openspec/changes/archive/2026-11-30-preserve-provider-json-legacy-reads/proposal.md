## Why

Applications can store the exported provider-domain Go values as JSON. Historical writers and compatibility tests establish old formats, but do not tell us which application archives still contain them. Transport retirement did not retire these readers.

## What changes

Record the supported legacy read forms and canonical write forms, characterize malformed-input limitations, and add local codec goldens. Keep the existing read adapters. Do not change production code, restore a transport, or approve a removal window.

## Capabilities

### Modified Capabilities

- `provider-wire`: document the local provider-domain compatibility decision separately from any HTTP contract.

## Impact

No write, read, HTTP, or release-version change. Migration is optional; any future removal requires a separate decision and migration plan.
