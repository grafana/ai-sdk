import { createHash } from "node:crypto";
import { cpSync, createReadStream, lstatSync, readFileSync, realpathSync } from "node:fs";
import { join } from "node:path";
import { command, type Run } from "./gateway-command.mts";

export type LinuxPlatform = "linux/amd64" | "linux/arm64";

export interface Image {
  requested: string;
  id: string;
  digests: string[];
  platform: LinuxPlatform;
}

function isLinuxPlatform(platform: string): platform is LinuxPlatform {
  return platform === "linux/amd64" || platform === "linux/arm64";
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
  return { requested: image, id: info.Id, digests: info.RepoDigests ?? [], platform: actual };
}

export function imageArgs(image: Image): string[] {
  return ["--pull", "never", "--platform", image.platform];
}

export function stagePlugin(source: string, destination: string) {
  cpSync(realpathSync(source), destination, { recursive: true });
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
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(path, { signal })) hash.update(chunk);
  return { sourceRevision, revisionVerified, backend, backendSHA256: hash.digest("hex"), backendModules };
}
