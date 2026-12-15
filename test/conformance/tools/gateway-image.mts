import { createHash } from "node:crypto";
import { cpSync, createReadStream, lstatSync, readFileSync, realpathSync } from "node:fs";
import { join, resolve } from "node:path";
import { command, type Run } from "./gateway-command.mts";

export type LinuxPlatform = "linux/amd64" | "linux/arm64";

export interface Image {
  requested: string;
  id: string;
  digests: string[];
  platform: LinuxPlatform;
  manifestDigest?: string;
}

const imageManifestTypes = new Set(["application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json"]);

interface ManifestDescriptor {
  digest: string;
  platform?: { os: string; architecture: string };
}

export interface RunningImage {
  id: string;
  manifest: ManifestDescriptor | null;
}

function pinnedDigest(reference: string) {
  return /@(sha256:[0-9a-f]{64})$/.exec(reference)?.[1];
}

function isLinuxPlatform(platform: string): platform is LinuxPlatform {
  return platform === "linux/amd64" || platform === "linux/arm64";
}

export function selectGrafanaImage(image: string, platform: string | undefined, server: { Os: string; Arch: string }, signal: AbortSignal, run: Run = command): Promise<Image> {
  return selectImage(image, platform ?? `${server.Os}/${server.Arch}`, signal, run);
}

export async function selectImage(image: string, platform: string | undefined, signal: AbortSignal, run: Run = command): Promise<Image> {
  if (platform !== undefined && !isLinuxPlatform(platform)) throw new Error(`unsupported image platform: ${platform}`);
  const selection = platform ? ["--platform", platform] : [];
  const inspect = () => run("docker", ["image", "inspect", ...selection, image], { signal });
  const output = await inspect().catch(async () => {
    signal.throwIfAborted();
    await run("docker", ["pull", ...selection, image], { timeout: 600_000, signal });
    return inspect();
  });
  const [info] = JSON.parse(output);
  const actual = `${info?.Os}/${info?.Architecture}`;
  if (!isLinuxPlatform(actual) || (platform && platform !== actual)) throw new Error(`unexpected ${image} platform: ${actual}${platform ? ` (wanted ${platform})` : ""}`);
  if (typeof info.Id !== "string" || !/^sha256:[0-9a-f]{64}$/.test(info.Id)) throw new Error(`missing immutable image ID for ${image}`);
  const digests: string[] = info.RepoDigests ?? [];
  const pinned = pinnedDigest(image);
  if (pinned && !digests.some(digest => pinnedDigest(digest) === pinned)) throw new Error(`missing pinned repository digest for ${image}`);
  const descriptor = info.Descriptor;
  const manifestDigest = imageManifestTypes.has(descriptor?.mediaType) ? descriptor.digest : undefined;
  if (platform && descriptor && !/^sha256:[0-9a-f]{64}$/.test(manifestDigest ?? "")) {
    throw new Error(`image inspection did not resolve a platform manifest for ${image} on ${platform}`);
  }
  const manifestPlatform = descriptor?.platform;
  if (manifestPlatform && `${manifestPlatform.os}/${manifestPlatform.architecture}` !== actual) {
    throw new Error(`image manifest platform does not match ${actual} for ${image}`);
  }
  return { requested: image, id: info.Id, digests, platform: actual, ...(manifestDigest && { manifestDigest }) };
}

export function imageArgs(image: Image): string[] {
  return ["--pull", "never", "--platform", image.platform];
}

export function imageReference(image: Image): string {
  return pinnedDigest(image.requested) ? image.requested : image.id;
}

export function verifyRunningImage(expected: Image, actual: RunningImage) {
  const descriptor = actual.manifest;
  const platform = descriptor?.platform;
  const manifestMatches = expected.manifestDigest && descriptor?.digest === expected.manifestDigest;
  if (!/^sha256:[0-9a-f]{64}$/.test(actual.id) ||
      (platform && `${platform.os}/${platform.architecture}` !== expected.platform) ||
      (expected.manifestDigest && descriptor && !manifestMatches) ||
      (actual.id !== expected.id && !manifestMatches)) {
    throw new Error(`running image does not match ${imageReference(expected)} on ${expected.platform}: ${JSON.stringify(actual)}`);
  }
}

export function stagePlugin(source: string, destination: string) {
  cpSync(realpathSync(source), destination, { recursive: true });
}

export async function verifyStagedCandidate(directory: string, checkout: string, signal: AbortSignal) {
  const { AI_GATEWAY_CANDIDATE_TAR: archive, AI_GATEWAY_CANDIDATE_TAR_SHA256: digest, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT, GITHUB_SHA } = process.env;
  if (archive === undefined && digest === undefined) return;
  if (!archive || !digest || !GITHUB_RUN_ID || !GITHUB_RUN_ATTEMPT || !GITHUB_SHA) {
    throw new Error("missing verified CI candidate archive, digest or workflow identity");
  }
  const script = resolve(import.meta.dirname, "../../../scripts/ci_gateway_package.py");
  await command("python3", [script, "verify", archive, directory, digest, "--identity", `${GITHUB_RUN_ID}:${GITHUB_RUN_ATTEMPT}:${GITHUB_SHA}`], { cwd: checkout, signal });
}

function packageFile(directory: string, name: string): string {
  const path = join(directory, name);
  if (!lstatSync(path).isFile()) throw new Error(`plugin ${name} must be a regular package file`);
  return path;
}

export async function pluginIdentity(directory: string, image: Image, checkoutRevision: string, signal: AbortSignal, run: Run = command) {
  const [os, arch] = image.platform.split("/");
  const { executable } = JSON.parse(readFileSync(packageFile(directory, "plugin.json"), "utf8"));
  if (executable !== "gpx_aigateway") throw new Error("plugin.json does not select the AI Gateway backend");
  const backend = `${executable}_${os}_${arch}`;
  const path = packageFile(directory, backend);
  const sourceRevision = readFileSync(packageFile(directory, "SOURCE_REVISION"), "utf8").trim();
  const revisionVerified = sourceRevision === checkoutRevision;
  if (!revisionVerified && sourceRevision !== "local-unverified: development build from an unverified working tree") {
    throw new Error("plugin SOURCE_REVISION does not match the candidate checkout");
  }
  const backendModules = await run("go", ["version", "-m", path], { signal });
  const settings = backendModules.split("\n").map(line => line.trim());
  if (!settings.includes(`build\tGOOS=${os}`) || !settings.includes(`build\tGOARCH=${arch}`)) {
    throw new Error(`${backend} does not contain Go build settings for ${image.platform}`);
  }
  if (revisionVerified && (!settings.includes(`build\tvcs.revision=${checkoutRevision}`) || !settings.includes("build\tvcs.modified=false"))) {
    throw new Error(`${backend} does not contain clean Go VCS build settings matching SOURCE_REVISION`);
  }
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(path, { signal })) hash.update(chunk);
  return { sourceRevision, revisionVerified, backend, backendSHA256: hash.digest("hex"), backendModules };
}
