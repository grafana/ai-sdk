## Why

The Gateway matrix binds replay to an address owned by the Linux Docker bridge.
Docker Desktop owns that bridge in its VM, so the same command cannot run from
macOS. The current report also chooses the Linux backend using the host Node
architecture rather than the Grafana image architecture.

## What Changes

- Run the existing offline replay and Bedrock TLS proxy inside the Grafana test network.
- Select and identify the packaged Linux backend from the image that Grafana runs.
- Document the same portable command and representative witness rows for both hosts.
- Keep the full required Linux matrix, fixtures, request/signature checks, and direct
  expectations unchanged. Do not change product networking or the race-enabled test host.

## Capabilities

### Modified Capabilities

- `conformance-testing`: portability, runtime isolation, and mounted backend provenance.

## Impact

Only the Docker matrix runner, its harness checks, and its operator guidance change.
