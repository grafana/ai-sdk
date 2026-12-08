## Context

The registered Vercel baseline is still the ProviderWire oracle. Its Gateway client sends a language-model request with ProviderWire model/stream headers; it does not speak the mounted OpenAI API. The official vendor SDKs are separate dependencies with separate pins.

## Decisions

- Use a shared front door and report, retaining the legacy ProviderWire CLI and its oracle. Register inbound scenarios by dialect, backend, host and concrete driver; use exact selectors for reproducibility.
- Run the first inbound scenario through the real Gateway plugin under the existing controllable platform host. Build both commands from the checkout and record the separately resolved Go modules; this is not a Grafana container or deployed Grafana evidence.
- Replay a labeled synthetic Responses stream derived from the existing Chat command contract. Assert the official SDK's assembled result and the replay's observed native request, not a Vercel UI golden. Do not write fixtures or expectations into registered fixture directories.
- Reconcile the selected row set independently of execution and distinguish lane-complete evidence from an all-lanes result. A failure before SDK invocation is not a compatibility finding.
