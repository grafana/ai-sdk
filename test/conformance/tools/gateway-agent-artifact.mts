import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { chmod, copyFile, mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { promisify } from "node:util";
import { agents, recordObject, type Agent } from "./gateway-agent-profiles.mts";
import { check } from "./inbound-record-case.mts";

const exec = promisify(execFile);
const downloads = "https://downloads.claude.ai";
const claude = { version: agents.claude.version, size: 370_271_672, sha256: "98d56f6ffe53469767a74864a38eaf359d62ef557a8de1b1ad524d61a66ec119" };
const fingerprint = "31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE";
const releases = {
  pi: ["earendil-works/pi", `v${agents.pi.version}`, "pi-linux-arm64.tar.gz", 58_892_743, "028f26cc2d025091b994193660d5dc08ad50a71b4ec14928661ae3c9ab6e2f9e", "pi"],
  opencode: ["anomalyco/opencode", `v${agents.opencode.version}`, "opencode-linux-arm64.tar.gz", 132_082_464, "6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372", "opencode"],
  codex: ["openai/codex", `rust-v${agents.codex.version}`, "codex-aarch64-unknown-linux-musl.tar.gz", 106_977_873, "29a507a2a3fd8f6cd94b96b762d281d299d15d7902dee6132d314b78cf9108eb", "codex-aarch64-unknown-linux-musl"],
} as const;

export async function fileSHA256(path: string, size?: number) {
  const file = await stat(path);
  check(file.isFile() && (size === undefined || file.size === size), "agent artifact size or type does not match the pin");
  const hash = createHash("sha256");
  for await (const bytes of createReadStream(path)) hash.update(bytes);
  return hash.digest("hex");
}

async function verifiedClaude(directory: string, binary: string) {
  const key = join(directory, "release.asc");
  const list = join(directory, "manifest.json");
  const signature = join(directory, "manifest.sig");
  const home = join(directory, "gnupg");
  const keyring = join(directory, "release.gpg");
  const release = `${downloads}/claude-code-releases/${claude.version}`;
  const command = async (file: string, args: string[], timeout = 10_000) => {
    try { return await exec(file, args, { maxBuffer: 32_768, timeout }); }
    catch (error) {
      check(!recordObject(error) || error.code !== 126, "artifact command policy denied; no retry");
      check(false, `Claude release verification could not complete: ${file}`);
    }
  };
  const get = (url: string, output: string, limit: number) => command("curl", ["--disable", "--fail", "--silent", "--proto", "=https", "--max-filesize", String(limit), "--output", output, url], 240_000);
  await mkdir(home, { mode: 0o700 });
  await get(`${downloads}/keys/claude-code.asc`, key, 16_384);
  await get(`${release}/manifest.json`, list, 65_536);
  await get(`${release}/manifest.json.sig`, signature, 16_384);
  await command("gpg", ["--no-options", "--homedir", home, "--batch", "--dearmor", "--output", keyring, key]);
  const status = await command("gpgv", ["--homedir", home, "--keyring", keyring, "--status-fd", "1", signature, list]);
  const signers = status.stdout.split("\n").filter(line => line.startsWith("[GNUPG:] VALIDSIG "));
  check(signers.length === 1 && signers[0].trimEnd().split(" ").at(-1) === fingerprint, "unexpected Claude release signing key");
  const manifest: unknown = JSON.parse(await readFile(list, "utf8"));
  check(recordObject(manifest) && manifest.version === claude.version && recordObject(manifest.platforms), "unexpected Claude release manifest");
  const entry = manifest.platforms["linux-arm64"];
  check(recordObject(entry) && entry.binary === "claude" && entry.checksum === claude.sha256 && entry.size === claude.size, "unexpected Claude release pin");
  await get(`${release}/linux-arm64/claude`, binary, claude.size);
  check(await fileSHA256(binary, claude.size) === claude.sha256, "Claude binary does not match the signed release");
}

export async function downloadArtifact(agent: Agent, directory: string) {
  await mkdir(directory, { mode: 0o700 });
  if (agent === "claude") {
    await verifiedClaude(directory, join(directory, "claude"));
    return;
  }
  const [repo, tag, asset] = releases[agent];
  await exec("gh", ["release", "download", tag, "--repo", repo, "--pattern", asset, "--dir", directory], { timeout: 240_000 });
}

export async function stageArtifact(agent: Agent, artifact: string, directory: string) {
  await mkdir(directory, { mode: 0o755 });
  const destination = join(directory, agent === "pi" ? "pi/pi" : agent);
  if (agent === "claude") {
    await copyFile(artifact, destination);
    check(await fileSHA256(destination, claude.size) === claude.sha256, "Claude binary does not match the pinned signed release");
  } else {
    const [, , asset, size, sha256, member] = releases[agent];
    const snapshot = join(directory, "..", asset);
    await copyFile(artifact, snapshot);
    check(await fileSHA256(snapshot, size) === sha256, "agent archive does not match the official release digest");
    const env = { PATH: process.env.PATH };
    const { stdout } = await exec("tar", ["-tzf", snapshot], { env, timeout: 30_000, maxBuffer: 128 * 1024 });
    const entries = stdout.split("\n").filter(name => name.split("/").at(-1) === member && /^(?:\.\/)?(?:[\w-]+\/)*[\w-]+$/.test(name));
    check(entries.length === 1, "agent binary missing from the verified archive");
    if (agent === "pi") {
      await exec("tar", ["-xzf", snapshot, "-C", directory], { env, timeout: 30_000 });
    } else {
      const { stdout: bytes } = await exec("tar", ["-xOzf", snapshot, "--", entries[0]], { env, encoding: "buffer", timeout: 30_000, maxBuffer: 512 * 1024 * 1024 });
      await writeFile(destination, bytes, { flag: "wx" });
    }
  }
  await chmod(destination, 0o555);
  return { platform: "linux/arm64", sha256: await fileSHA256(destination) };
}
