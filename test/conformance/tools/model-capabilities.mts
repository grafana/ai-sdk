import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { canonicalJSON, exportReference, providers, repoRoot, type Reference } from "./model-capabilities-export.mts";
import { checkGenerated, formatGo, renderCatalog } from "./model-capabilities-tables.mts";

const parityTest = "TestModelCapabilityCatalogParity";

export function requireParityPass(output: string) {
  const events = output.trim().split("\n").filter(Boolean).map(line => JSON.parse(line));
  if (!events.some(event => event.Action === "pass" && event.Test === parityTest)) {
    throw new Error(`${parityTest} did not pass`);
  }
}

function compareGoLookups(json: string) {
  const scratch = mkdtempSync(join(tmpdir(), "model-capabilities-"));
  try {
    const path = join(scratch, "reference.json");
    writeFileSync(path, json);
    const run = spawnSync("go", ["test", "-mod=readonly", "-tags", "conformance", "-count=1", "-json", "-run", `^${parityTest}$`, "."], {
      cwd: new URL("test/conformance/", repoRoot),
      env: { ...process.env, AI_SDK_MODEL_CAPABILITIES_REFERENCE: path },
      encoding: "utf8",
      stdio: ["ignore", "pipe", "inherit"],
      maxBuffer: 8 * 1024 * 1024,
    });
    if (run.error) throw run.error;
    if (run.status !== 0) {
      process.stderr.write(run.stdout);
      throw new Error(`${parityTest} failed (${run.status ?? run.signal})`);
    }
    requireParityPass(run.stdout);
    console.log(`${parityTest} passed`);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

if (import.meta.main) {
  const [mode] = process.argv.slice(2);
  if (mode !== "--write" && mode !== "--check") throw new Error("expected --write or --check");
  const json = canonicalJSON(await exportReference());
  const reference: Reference = JSON.parse(json);
  const generated = providers.map(provider => ({
    url: new URL(`providers/${provider}/model_capabilities_generated.go`, repoRoot),
    source: formatGo(renderCatalog(reference.commit, provider, reference.catalogs[provider])),
  }));

  for (const { url, source } of generated) {
    if (mode === "--write") writeFileSync(url, source);
    else checkGenerated(url.pathname, source, readFileSync(url, "utf8"));
  }

  if (mode === "--check") compareGoLookups(json);
}
