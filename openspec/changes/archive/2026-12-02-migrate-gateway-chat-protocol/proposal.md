## Why

The standalone Chat command contracts cover more than a successful text stream. The shared suite needs the existing SDK and native-request assertions before the standalone check can be retired.

## What Changes

- Run the legacy Chat protocol cases through the shared mounted inbound inventory with their original SDK and backend combinations.
- Check backend-specific syntax and continuation linkage as well as the SDK results.
- Compare the unified and standalone suites on the same candidate. Keep the standalone invocation required.

## Capabilities

### Modified Capabilities

- `conformance-testing`: reconcile Chat protocol assertions while the standalone suite remains required.

## Impact

Test infrastructure and documentation only. No Gateway behavior, version pins, provider recordings, ProviderWire oracle, or required checks change.
