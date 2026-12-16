import { rowID, runMatrix } from "./gateway-matrix.mts";
import { codexLimits } from "./gateway-codex-protocol.mts";
import { createCodexWorkspace } from "./gateway-codex-workspace.mts";

const pin = {
  version: "0.164.0",
  tag: "rust-v0.164.0",
  sourceRevision: "6aaac694803004a63c6f393d153c96d22521a6b9",
  package: "codex-package-aarch64-unknown-linux-musl.tar.gz",
  archiveSha256: "5918add6c7e9cf1e14a9af1b4c0f4bf1d24a43903faac26df5dc4c019ea91bd5",
} as const;

const rows = ["responses-read-edit", "responses-interrupt"].map(scenario => ({ id: rowID(`agent/${scenario}`, "codex") }));

export async function codexPreflight(args: readonly string[]) {
  const selected = args.length === 2 && args[0] === "--row" ? rows.find(row => row.id === args[1]) : undefined;
  if (!selected) return { error: "select-one-codex-preflight-row" } as const;

  const result = await runMatrix([selected], {
    signal: AbortSignal.timeout(codexLimits.durationMs),
    stage: "preflight",
    attempt(_row, state) {
      let workspace;
      try {
        workspace = createCodexWorkspace();
        state.errors.push(workspace.matches("initial") ? "exact-stock-tool-restriction-unverified" : "workspace-verification-failed");
      } catch {
        state.errors.push("workspace-setup-failed");
      } finally {
        try { workspace?.close(); }
        catch { state.errors.push("workspace-cleanup-failed"); }
      }
      return Promise.resolve(undefined);
    },
  });
  return { source: "offline-protocol", pin, limits: codexLimits, row: result.rows[0] } as const;
}

if (import.meta.main) {
  try {
    const result = await codexPreflight(process.argv.slice(2));
    process.stdout.write(JSON.stringify(result) + "\n");
    process.exitCode = "error" in result ? 1 : 2;
  } catch {
    process.stdout.write('{"error":"codex-preflight-failed"}\n');
    process.exitCode = 1;
  }
}
