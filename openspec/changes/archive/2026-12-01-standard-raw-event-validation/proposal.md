## Why

Raw provider events can echo credentials. The Gateway must reject ambiguous JSON before projecting those credentials, but it does not need to maintain its own duplicate-member scanner.

## What Changes

- Validate raw stream values with Go's standard strict JSON validator.
- Keep opaque number tokens, opt-in delivery, and credential projection. The validator also rejects unpaired escaped surrogates rather than forwarding them.

## Capabilities

### Modified Capabilities

- `gateway-raw-output`: Specify JSON string escape validity at the raw disclosure boundary.

## Impact

ProviderWire V4 raw stream projection only. Ordinary request and SDK JSON decoding, authentication, retention, retry, and telemetry are unchanged.
