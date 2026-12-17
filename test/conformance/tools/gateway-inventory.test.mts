import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { discoverGatewayInventory } from "./gateway-conformance.mts";
import { scope } from "./gateway-conformance-report.mts";

const deps = { openai: "7.65.0", "@anthropic-ai/sdk": "1.14.0", "@ai-sdk/gateway": "4.0.163" };
const wireID = "providerwire/openai-compatible/recorded/chat-text/go";
const inboundID = "inbound/openai-compatible/recorded/chat-text/openai-chat-completions/openai-node";

function inventory(t: test.TestContext) {
  const root = mkdtempSync(join(tmpdir(), "gateway-inventory-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const gateway = join(root, "gateway");
  mkdirSync(gateway);
  writeFileSync(join(gateway, "go.mod"), "require (\n\tgithub.com/openai/openai-go/v3 v3.108.0\n\tgithub.com/anthropics/anthropic-sdk-go/v2 v2.15.0\n)\n");
  writeFileSync(join(root, "go.mod"), "require (\n\tgithub.com/grafana/ai-sdk/providers/grafana v0.1.0\n)\n");
  const casePath = "openai-compatible/recorded/chat-text";
  mkdirSync(join(root, casePath), { recursive: true });
  writeFileSync(join(root, casePath, "config.yaml"), "model: test\n");
  const inboundPath = join(root, "testdata/inbound", casePath);
  return { inboundPath, root, gateway };
}

test("ProviderWire inventory is independent of missing or invalid inbound fixtures", t => {
  const { inboundPath, root, gateway } = inventory(t);
  for (const broken of ["missing", "empty", "symlink"]) {
    if (broken === "empty") mkdirSync(join(inboundPath, ".."), { recursive: true });
    if (broken === "symlink") symlinkSync(join(root, "openai-compatible/recorded/chat-text"), inboundPath, "dir");
    const byLane = discoverGatewayInventory(root, gateway, deps, { lane: "providerwire" });
    assert.equal(byLane.inbound.length, 0, broken);
    assert.equal(byLane.rows.length, 2, broken);
    assert.ok(byLane.rows.every(row => row.lane === "providerwire"), broken);
    const exact = discoverGatewayInventory(root, gateway, deps, { id: wireID });
    assert.deepEqual(exact.rows.map(row => row.id), [wireID], broken);
    assert.deepEqual(exact.wireRows.map(row => [row.id, row.identity.id]), [["openai-compatible/recorded/chat-text/go", wireID]], broken);
    assert.throws(() => discoverGatewayInventory(root, gateway, deps, { lane: "inbound" }), /ENOENT|no recorded Chat cases|must be a directory/);
    assert.throws(() => discoverGatewayInventory(root, gateway, deps, {}), /ENOENT|no recorded Chat cases|must be a directory/);
  }
});

test("inbound inventory does not require ProviderWire fixtures", t => {
  const { inboundPath, root, gateway } = inventory(t);
  rmSync(join(root, "openai-compatible"), { recursive: true });
  rmSync(join(root, "go.mod"));
  mkdirSync(inboundPath, { recursive: true });
  mkdirSync(join(root, "testdata/inbound/anthropic/recorded/messages-text"), { recursive: true });
  const lane = { lane: "inbound" } as const;
  const byLane = discoverGatewayInventory(root, gateway, deps, lane);
  assert.equal(scope(lane), "full-lane");
  assert.equal(byLane.wireRows.length, 0);
  assert.deepEqual(byLane.rows.map(row => row.client).sort(), ["anthropic-go", "anthropic-node", "openai-go", "openai-node"]);
  assert.ok(byLane.rows.every(row => row.lane === "inbound"));
  assert.deepEqual(byLane.inbound.filter(row => row.testsNativeFields).map(row => row.client).sort(), ["anthropic-node", "openai-node"]);
  const id = { id: inboundID };
  assert.equal(scope(id), "filtered");
  assert.deepEqual(discoverGatewayInventory(root, gateway, deps, id).rows.map(row => row.id), [inboundID]);
  assert.throws(() => discoverGatewayInventory(root, gateway, deps, {}), /no fixtures matched gateway inventory/);
});

test("full and cross-lane selectors still discover both inventories", t => {
  const { inboundPath, root, gateway } = inventory(t);
  mkdirSync(inboundPath, { recursive: true });
  const full = discoverGatewayInventory(root, gateway, deps, {});
  assert.equal(full.rows.length, 4);
  assert.equal(scope({}), "full-gateway");
  const filtered = discoverGatewayInventory(root, gateway, deps, { scenario: "openai-compatible/recorded/chat-text" });
  assert.deepEqual(filtered.rows, full.rows);
  assert.throws(() => discoverGatewayInventory(root, gateway, deps, { lane: "providerwire", id: inboundID }), /no rows matched/);
  assert.throws(() => discoverGatewayInventory(root, gateway, deps, { id: "inbound/nonexistent" }), /no rows matched/);
  assert.throws(() => discoverGatewayInventory(root, gateway, deps, { id: "unknown/nonexistent" }), /no rows matched/);
});
