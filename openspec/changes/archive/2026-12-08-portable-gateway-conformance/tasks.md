## 1. Portable offline runtime

- [x] 1.1 Isolate Grafana and the shared replay/proxy sidecar and preserve attempt evidence and cleanup.
- [x] 1.2 Select the image platform and verify and identify its matching packaged backend.

## 2. Verification and documentation

- [x] 2.1 Test lifecycle, topology, and image/backend selection; preserve the full Linux gate.
- [x] 2.2 Document prerequisites, exact representative rows, and evidence limits.

## Runtime acceptance

Obtain evidence for ordinary and signed streaming rows with both clients on
native Linux Docker and actual macOS Docker Desktop. The deterministic harness
checks do not establish either mounted result.
