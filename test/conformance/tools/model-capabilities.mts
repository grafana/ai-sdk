import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { canonicalJSON, exportReference, providers, repoRoot, type Reference } from "./model-capabilities-export.mts";
import { checkGenerated, formatGo, renderCatalog } from "./model-capabilities-tables.mts";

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

if (mode === "--check") {
  const scratch = mkdtempSync(join(tmpdir(), "model-capabilities-"));
  try {
    const path = join(scratch, "reference.json");
    writeFileSync(path, json);
    execFileSync("go", ["test", "-mod=readonly", "-tags", "conformance", "-run", "^TestModelCapabilityCatalogParity$", "-v", "."], {
      cwd: new URL("test/conformance/", repoRoot),
      env: { ...process.env, AI_SDK_MODEL_CAPABILITIES_REFERENCE: path },
      stdio: "inherit",
    });
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}
