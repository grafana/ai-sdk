import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { imageArgs, imageReference, pluginIdentity, selectImage, stagePlugin, verifyRunningImage } from "./gateway-image.mts";
import type { Run } from "./gateway-command.mts";

const signal = new AbortController().signal;
const id = `sha256:${"a".repeat(64)}`;
const imageInfo = { Id: id, Os: "linux", Architecture: "amd64", RepoDigests: [`grafana/grafana@${id}`] };

test("image selection pins the inspected platform and ID and pulls a missing variant", async () => {
  const calls: string[][] = [];
  const run: Run = async (_file, args) => {
    calls.push(args);
    if (calls.length === 1) throw new Error("missing variant");
    return JSON.stringify([imageInfo]);
  };
  const image = await selectImage("grafana/grafana:tag", "linux/amd64", signal, run);
  assert.deepEqual(calls, [
    ["image", "inspect", "--platform", "linux/amd64", "grafana/grafana:tag"],
    ["pull", "--platform", "linux/amd64", "grafana/grafana:tag"],
    ["image", "inspect", "--platform", "linux/amd64", "grafana/grafana:tag"],
  ]);
  assert.deepEqual(image, { requested: "grafana/grafana:tag", id, digests: imageInfo.RepoDigests, platform: "linux/amd64" });
  assert.deepEqual(imageArgs(image), ["--pull", "never", "--platform", "linux/amd64"]);
});

test("image selection rejects a nonmatching platform or a missing immutable ID", async () => {
  const run: Run = async () => JSON.stringify([imageInfo]);
  await assert.rejects(selectImage("grafana", "linux/arm64", signal, run), /linux\/amd64.*wanted linux\/arm64/);
  await assert.rejects(selectImage("grafana", undefined, signal, async () => JSON.stringify([{ ...imageInfo, Os: "windows" }])), /unexpected.*windows\/amd64/);
  await assert.rejects(selectImage("grafana", undefined, signal, async () => JSON.stringify([{ ...imageInfo, Id: "tag" }])), /missing immutable image ID/);
});

test("digest-pinned selection accepts Desktop’s distinct variant and container IDs only when identity matches", async () => {
  const root = `sha256:${"b".repeat(64)}`;
  const reference = `grafana/grafana:nightly@${root}`;
  const manifest = { digest: id, platform: { os: "linux", architecture: "amd64" } };
  const run: Run = async () => JSON.stringify([{ ...imageInfo, Descriptor: manifest, RepoDigests: [`grafana/grafana@${root}`] }]);
  const selected = await selectImage(reference, "linux/amd64", signal, run);
  assert.equal(imageReference(selected), reference);
  assert.equal(selected.manifestDigest, id);
  verifyRunningImage(selected, { id: root, manifest });
  verifyRunningImage(selected, { id, manifest: null });
  assert.throws(() => verifyRunningImage(selected, { id: root, manifest: null }), /running image does not match/);
  assert.throws(() => verifyRunningImage(selected, { id, manifest: { ...manifest, digest: root } }), /running image does not match/);
  assert.throws(() => verifyRunningImage(selected, { id, manifest: { ...manifest, platform: { os: "linux", architecture: "arm64" } } }), /running image does not match/);
  await assert.rejects(selectImage(reference, "linux/amd64", signal, async () => JSON.stringify([imageInfo])), /missing pinned repository digest/);
  const unpinned = await selectImage("grafana/grafana:nightly", undefined, signal, run);
  assert.equal(imageReference(unpinned), id);
});

test("staging a symlinked package root copies the directory rather than the link", t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-image-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const source = join(directory, "source");
  const link = join(directory, "link");
  const staged = join(directory, "staged");
  mkdirSync(source);
  writeFileSync(join(source, "plugin.json"), "original");
  symlinkSync(source, link);
  stagePlugin(link, staged);
  writeFileSync(join(source, "plugin.json"), "modified");
  assert.equal(lstatSync(staged).isDirectory(), true);
  assert.equal(readFileSync(join(staged, "plugin.json"), "utf8"), "original");
});

test("packaged backend evidence follows the image architecture, not the Node host", async t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-image-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const arch = process.arch === "arm64" ? "amd64" : "arm64";
  const image = await selectImage("grafana", undefined, signal, async () => JSON.stringify([{ ...imageInfo, Architecture: arch }]));
  const backend = `gpx_aigateway_linux_${arch}`;
  writeFileSync(join(directory, backend), "candidate");
  writeFileSync(join(directory, "SOURCE_REVISION"), "candidate-revision\n");
  writeFileSync(join(directory, "plugin.json"), JSON.stringify({ executable: "gpx_aigateway" }));
  const modules = `module\n\tbuild\tGOOS=linux\n\tbuild\tGOARCH=${arch}\n`;
  const checkout = "candidate-revision";
  const identity = await pluginIdentity(directory, image, checkout, signal, async (file, args) => {
    assert.equal(file, "go");
    assert.deepEqual(args, ["version", "-m", join(directory, backend)]);
    return modules;
  });
  assert.deepEqual(identity, {
    backend, backendSHA256: createHash("sha256").update("candidate").digest("hex"),
    sourceRevision: checkout, revisionVerified: true, backendModules: modules,
  });
  await assert.rejects(pluginIdentity(directory, image, checkout, signal, async () => modules.replace("GOOS=linux", "GOOS=darwin")), /does not contain Go build settings/);
  await assert.rejects(pluginIdentity(directory, image, "other", signal, async () => modules), /does not match/);
  const marker = "local-unverified: development build from an unverified working tree";
  writeFileSync(join(directory, "SOURCE_REVISION"), `${marker}\n`);
  const local = await pluginIdentity(directory, image, checkout, signal, async () => modules);
  assert.equal(local.sourceRevision, marker);
  assert.equal(local.revisionVerified, false);
  assert.equal(local.backendSHA256, identity.backendSHA256);
  rmSync(join(directory, backend));
  await assert.rejects(pluginIdentity(directory, image, checkout, signal, async () => modules), /no such file/i);
  symlinkSync(join(directory, "plugin.json"), join(directory, backend));
  await assert.rejects(pluginIdentity(directory, image, checkout, signal, async () => modules), /must be a regular package file/);
});
