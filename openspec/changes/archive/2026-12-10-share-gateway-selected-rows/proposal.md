## Why

Gateway conformance needs to run an already-selected inventory without rebuilding selectors or joining results back to a separate list. ProviderWire is the first consumer; its fixture evidence and SDK-owned orchestration stay unchanged.

## What Changes

- Share sequential execution, client invocation attribution, failure stages, row evidence finalization, and inventory checks.
- Make the packaged ProviderWire runner callable with selected rows while retaining the standalone command and artifacts.
- Keep local executable and module replacement paths out of module evidence.

## Capabilities

### Modified Capabilities

- `conformance-testing`: execute selected Gateway rows with stable identities and trustworthy evidence.

## Impact

Gateway conformance tooling and offline tests only. No provider, protocol, fixture, host, or CI contract changes.
