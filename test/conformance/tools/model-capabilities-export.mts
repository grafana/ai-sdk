import { deepStrictEqual } from "node:assert";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { homedir } from "node:os";
import { join } from "node:path";
import { parse } from "yaml";

export const repoRoot = new URL("../../../", import.meta.url);
export const providers = ["anthropic", "openai"] as const;
export type Provider = (typeof providers)[number];
export type Catalog = Record<string, unknown>;
export type Reference = { commit: string; catalogs: Record<Provider, Catalog> };

type Lookup = (id: string) => unknown;
const missing = ["", "*", "constructor", "__proto__", "custom-model"];
const missingByProvider: Record<Provider, string[]> = {
  anthropic: ["Claude-sonnet-5-5", " claude-sonnet-5-5 ", "claude-opus-4-1", "claude-sonnet-4-6@20260217", "anthropic.claude-sonnet-5-5"],
  openai: ["GPT-6.3-astra", " gpt-6.3-astra ", "gpt-6.3-astra-2026-12-01", "gpt-3.5-turbo-instruct", "gpt-4o-mini-tts-2025-03-20", "openai.gpt-6.3-astra"],
};

export function object(value: unknown, path: string): Catalog {
  if (value == null || typeof value !== "object" || Array.isArray(value)) {
    throw new Error(`${path}: expected object`);
  }
  return value as Catalog;
}

export function canonicalJSON(value: unknown): string {
  return JSON.stringify(value, (_key, current: unknown) => {
    if (current === null || typeof current !== "object" || Array.isArray(current)) return current;
    return Object.fromEntries(Object.entries(current).sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0));
  }, 2) + "\n";
}

export function versionMatches(manifest: unknown, name: string, version: unknown) {
  const actual = object(manifest, name);
  if (typeof version !== "string" || actual.name !== name || actual.version !== version) {
    throw new Error(`expected registered ${name}@${String(version)}, got ${String(actual.name)}@${String(actual.version)}`);
  }
}

export function collectCatalog(provider: Provider, npmKeys: string[], sourceKeys: string[], imageKeys: string[], npm: Lookup, source: Lookup): Catalog {
  deepStrictEqual([...npmKeys].sort(), [...sourceKeys].sort(), `${provider}: npm/source catalog inventory mismatch`);
  const ids = [...new Set([...sourceKeys, ...imageKeys])].sort();
  if (!ids.length) throw new Error(`${provider}: empty public catalog`);
  const rows: [string, unknown][] = ids.map(id => {
    const result = npm(id);
    if (result == null) throw new Error(`${provider}/${id}: missing public metadata`);
    deepStrictEqual(canonicalJSON(result), canonicalJSON(source(id)), `${provider}/${id}: npm/source projection mismatch`);
    return [id, result];
  });
  for (const id of [...missing, ...missingByProvider[provider]]) {
    if (npm(id) !== undefined || source(id) !== undefined) throw new Error(`${provider}/${id}: expected no public metadata`);
    rows.push([id, null]);
  }
  return Object.fromEntries(rows);
}

export function catalogBaseline() {
  const baseline = object(parse(readFileSync(new URL("test/conformance/upstream.yaml", repoRoot), "utf8")), "baseline");
  const packages = object(baseline.packages, "baseline packages");
  const { commit } = object(baseline.upstream, "baseline upstream");
  if (typeof commit !== "string" || !/^[0-9a-f]{40}$/.test(commit)) {
    throw new Error("upstream.commit must be an exact commit SHA");
  }
  return { commit, packages };
}

export async function exportReference(root = process.env.AI_SDK_UPSTREAM_ROOT ?? join(homedir(), "src", "ai")): Promise<Reference> {
  const { commit, packages } = catalogBaseline();
  for (const name of ["ai", "@ai-sdk/provider", "@ai-sdk/provider-utils", ...providers.map(p => `@ai-sdk/${p}`)]) {
    versionMatches(JSON.parse(readFileSync(new URL(import.meta.resolve(`${name}/package.json`)), "utf8")), name, packages[name]);
  }

  function sourceFile(path: string): string {
    return execFileSync("git", ["--no-replace-objects", "-C", root, "show", `${commit}:${path}`], {
      encoding: "utf8", stdio: ["ignore", "pipe", "pipe"],
    });
  }

  async function load(provider: Provider): Promise<Catalog> {
    const name = `@ai-sdk/${provider}`;
    const path = `packages/${provider}`;
    versionMatches(JSON.parse(sourceFile(`${path}/package.json`)), name, packages[name]);
    const code = stripTypeScriptTypes(sourceFile(`${path}/src/${provider}-model-catalog.ts`));
    const source = await import(`data:text/javascript;base64,${Buffer.from(code).toString("base64")}`);
    const npm = await import(name);
    const internal = await import(`${name}/internal`);
    const catalogKey = `${provider}ModelCatalog`;
    const lookupKey = `${provider}ModelCapabilities`;
    const npmLookup = npm[lookupKey];
    const sourceLookup = source[lookupKey];
    if (typeof npmLookup !== "function" || typeof sourceLookup !== "function") {
      throw new Error(`${provider}: missing public lookup export`);
    }
    return collectCatalog(
      provider,
      Object.keys(object(internal[catalogKey], `${provider} npm catalog`)),
      Object.keys(object(source[catalogKey], `${provider} source catalog`)),
      provider === "openai" ? Object.keys(object(source.openaiImageModelMaxImagesPerCall, "OpenAI image inventory")) : [],
      npmLookup, sourceLookup,
    );
  }

  return { commit, catalogs: { anthropic: await load("anthropic"), openai: await load("openai") } };
}
