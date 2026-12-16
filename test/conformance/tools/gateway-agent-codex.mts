import type { Identity } from "./gateway-conformance-report.mts";

export const codexRelease = {
  version: "0.164.0",
  tag: "rust-v0.164.0",
  sourceRevision: "6aaac694803004a63c6f393d153c96d22521a6b9",
  package: "codex-package-aarch64-unknown-linux-musl.tar.gz",
  archiveSha256: "5918add6c7e9cf1e14a9af1b4c0f4bf1d24a43903faac26df5dc4c019ea91bd5",
} as const;

export const codexRows = ["responses-read-edit", "responses-interrupt"].map(scenario => ({
  id: `agent/${scenario}/codex`, lane: "agent", scenario, client: "codex", clientVersion: codexRelease.version,
  inboundAPI: "openai-responses", nativeBackend: "openai-responses", host: "platform-test-host", source: "synthetic",
} as const satisfies Identity));
