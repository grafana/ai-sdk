## Context

The matrix already reuses the registered provider fixture corpus and the direct
oracle. The matching Vercel sources at the registered commit define JSON/SSE at
the Gateway client boundary and JSON/AWS EventStream at the Bedrock provider
boundary. This change is test infrastructure only; it does not change either
protocol, the providers, client versions, request normalization, or fixtures.

## Decisions

- Follow the end-to-end Compose pattern of service names on a shared network.
  Use a single run-owned internal bridge and one Node sidecar for all replay
  listeners and the existing allowlisted TLS proxy. Disable ambient proxy
  configuration. No container gets a Docker socket, writable host checkout, or
  published port. The host orchestrator transfers prepared fixture bytes and
  retrieves capture state with Docker exec through a sidecar-local control socket.
- Keep both existing public clients on the host. An ephemeral IPv4 loopback TCP
  listener streams to Grafana via Docker exec on the sidecar. Internal-only
  bridge networks do not reliably support Docker port publication; opening a
  second, externally routed network to publish Grafana would weaken isolation.
  TCP forwarding does not reinterpret the callers' HTTP or SSE.
- Inspect the concrete platform selected for Grafana (explicit or the daemon
  platform) before launch. An image index is not the platform manifest. Launch
  Grafana by its pinned repository reference, or by the inspected image ID when no digest was
  requested. Compare the running container identity with the selected image
  ID or platform manifest; image stores can report different IDs for the
  same manifest. Select the corresponding Linux package executable, validate its build
  architecture, and retain its digest and module inventory in evidence. The
  optional Grafana platform is for explicit selection, including emulation;
  host architecture is diagnostic only.

## Trade-offs

Docker exec adds bounded per-row control overhead without an externally reachable
control service. Docker Desktop can require image emulation when the pinned
Grafana image does not contain a native variant; report what ran, not what the
host could run. A representative Desktop run is not a full Desktop matrix or
production/live-provider certification.
