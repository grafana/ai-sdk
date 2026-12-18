import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { canonicalJSON, collectCatalog, versionMatches } from "./model-capabilities-export.mts";
import { checkGenerated, renderCatalog } from "./model-capabilities-tables.mts";
import { requireParityPass } from "./model-capabilities.mts";

const commit = "a".repeat(40);
const image = {
  operation: "image",
  capabilities: { sizes: { description: "Model decides" }, fileInput: false, maskInput: "unknown" },
};
const row = (endpoint: unknown = image) => ({ provider: "openai", modelId: "test-image", endpoints: { image: endpoint } });
const render = (endpoint?: unknown) => renderCatalog(commit, "openai", { "test-image": row(endpoint) });

describe("model catalog export", () => {
  it("recursively sorts keys, preserves arrays, and omits undefined fields", () => {
    const a = { z: "unknown", a: { d: [{ condition: "Use a tool" }, false], b: true, c: undefined } };
    const b = { a: { b: true, d: [{ condition: "Use a tool" }, false] }, z: "unknown" };
    assert.equal(canonicalJSON(a), canonicalJSON(b));
    assert.deepEqual(JSON.parse(canonicalJSON(a)), b);
  });

  it("includes aliases, deduplicates publication keys, and probes non-public IDs", () => {
    const lookup = (id: string) => ["test-image", "alias"].includes(id) ? { ...row(), modelId: id } : undefined;
    const catalog = collectCatalog("openai", ["test-image"], ["test-image"], ["alias", "test-image"], lookup, lookup);
    assert.deepEqual(catalog.alias, { ...row(), modelId: "alias" });
    assert.deepEqual(catalog["test-image"], row());
    for (const id of ["*", "__proto__", "constructor", "gpt-4o-mini-tts-2025-03-20"]) assert.equal(catalog[id], null);
  });

  it("rejects version, inventory, and projection mismatches", () => {
    const none = () => undefined;
    assert.throws(() => versionMatches({ name: "@ai-sdk/openai", version: "1.2.3" }, "@ai-sdk/openai", "1.2.4"), /expected registered/);
    assert.throws(() => collectCatalog("openai", ["a"], ["b"], [], none, none), /inventory mismatch/);
    assert.throws(() => collectCatalog("openai", ["a"], ["a"], [], none, none), /missing public metadata/);
    assert.throws(() => collectCatalog("openai", ["a"], ["a"], [], row, none), /projection mismatch/);
    assert.throws(() => collectCatalog("openai", ["a"], ["a"], [], row, row), /expected no public metadata/);
  });
});

describe("model catalog Go tables", () => {
  it("preserves explicit false, unknown, and conditional support separately from omission", () => {
    const generated = render({ ...image, capabilities: { ...image.capabilities, maskInput: { condition: "Only with mask" } } });
    assert.match(generated, /FileInput: provider.ModelCapability\{State: provider.CapabilityUnsupported\}/);
    assert.match(generated, /MaskInput: provider.ModelCapability\{State: provider.CapabilityConditional, Condition: "Only with mask"\}/);
    assert.doesNotMatch(generated, /MaxImagesPerCall/);
    assert.match(render(), /MaskInput: provider.ModelCapability\{State: provider.CapabilityUnknown\}/);
  });

  it("rejects a new field, endpoint, operation mismatch, or invalid support variant", () => {
    assert.throws(() => render({ ...image, capabilities: { ...image.capabilities, newField: false } }), /unexpected field/);
    assert.throws(() => render({ ...image, operation: "language" }), /expected operation image/);
    assert.throws(() => render({ ...image, capabilities: { ...image.capabilities, fileInput: "maybe" } }), /expected object/);
    assert.throws(() => render({ ...image, capabilities: { ...image.capabilities, fileInput: { condition: "" } } }), /nonempty condition/);
    assert.throws(() => render({ ...image, capabilities: { sizes: [] } }), /missing field/);
    assert.throws(() => renderCatalog(commit, "openai", { "test-image": { ...row(), endpoints: { constructor: image } } }), /unexpected endpoint/);
  });

  it("requires the named Go differential to have run and passed", () => {
    const report = (Action: string, Test?: string) => JSON.stringify({ Action, Test });
    assert.throws(() => requireParityPass(report("pass")), /did not pass/);
    assert.throws(() => requireParityPass(report("skip", "TestModelCapabilityCatalogParity")), /did not pass/);
    assert.doesNotThrow(() => requireParityPass(report("pass", "TestModelCapabilityCatalogParity")));
  });

  it("rejects stale output instead of rewriting it in check mode", () => {
    const generated = render();
    checkGenerated("catalog.go", generated, generated);
    assert.throws(() => checkGenerated("catalog.go", generated, generated.trim()), /stale model capabilities/);
  });
});
