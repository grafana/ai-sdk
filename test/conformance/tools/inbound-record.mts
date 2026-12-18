import { execFileSync } from "node:child_process";
import { createHash, generateKeyPairSync, randomUUID } from "node:crypto";
import { chmodSync, copyFileSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, isAbsolute, join, resolve } from "node:path";
import { createInterface } from "node:readline/promises";
import type { RequestListener } from "node:http";
import { stringify } from "yaml";
import { startNativeProviderProxy } from "../../../ai-gateway/test/providerwire-v4/native-provider-proxy.ts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { check, checkRequest, loadRecordingCases, RecordingError, screenPublic, transportFailure, type RecordingCase } from "./inbound-record-case.mts";
import { checkSDKResult, clientSDK, continueRequest, observeSDK, vertexOAuthHost, vertexRecordingClient, type Observation } from "./inbound-record-sdk.mts";
import { listenLocal, nativeHost, screenExchange, startTap, withRecordingEndpoint, type NativeExchange } from "./inbound-record-transport.mts";
import { acquisitionMetadataFile, acquisitionRequestFile, acquisitionSDKFile } from "./official-profile.mts";

const gateway = resolve(import.meta.dirname, "../../../ai-gateway");
const recordingSDK = (c: RecordingCase) => clientSDK(c.api, c.mode === "direct" && c.backend.provider === "vertex");

interface Settings {
  env: NodeJS.ProcessEnv;
  binaries?: string;
  localTargets?: Readonly<Record<string, URL>>;
}

interface Credentials { key: string; env: Record<string, string>; catalog: Record<string, string> }

function configuredSecrets(env: NodeJS.ProcessEnv) {
  const names = ["OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "VERTEX_SERVICE_ACCOUNT_KEY"];
  return new Set(names.flatMap(name => env[name] ? [env[name]!] : []));
}

function backendCredentials(c: RecordingCase, env: NodeJS.ProcessEnv, secrets: Set<string>): Credentials {
  function requireEnv(name: string) {
    const value = env[name];
    check(value && value.trim(), `recording requires ${name}`);
    secrets.add(value);
    return value;
  }
  const backend = c.backend;
  if (backend.provider === "bedrock") {
    return { key: "", env: {
      AWS_ACCESS_KEY_ID: requireEnv("AWS_ACCESS_KEY_ID"), AWS_SECRET_ACCESS_KEY: requireEnv("AWS_SECRET_ACCESS_KEY"),
      ...(env.AWS_SESSION_TOKEN ? { AWS_SESSION_TOKEN: requireEnv("AWS_SESSION_TOKEN") } : {}),
      AWS_CONFIG_FILE: "/dev/null", AWS_SHARED_CREDENTIALS_FILE: "/dev/null", AWS_EC2_METADATA_DISABLED: "true",
    }, catalog: { type: "bedrock", region: backend.region } };
  }
  if (backend.provider === "vertex") {
    const document = requireEnv("VERTEX_SERVICE_ACCOUNT_KEY");
    try {
      const { private_key, client_email } = JSON.parse(document);
      check(typeof private_key === "string" && typeof client_email === "string", "invalid Vertex service account");
      secrets.add(private_key);
      secrets.add(client_email);
    } catch { throw new RecordingError("invalid Vertex service account"); }
    return { key: "", env: { VERTEX_SERVICE_ACCOUNT_KEY: document }, catalog: {
      type: "vertex", project: backend.project, location: backend.location, auth: "service-account", serviceAccountKeyEnv: "VERTEX_SERVICE_ACCOUNT_KEY",
    } };
  }
  return { key: requireEnv(backend.provider === "anthropic" ? "ANTHROPIC_API_KEY" : "OPENAI_API_KEY"),
    env: {}, catalog: { type: backend.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY" } };
}

function localGatewayCertificate(hosts: string[]) {
  const { privateKey: key } = generateKeyPairSync("rsa", { modulusLength: 2048, publicKeyEncoding: { type: "spki", format: "pem" },
    privateKeyEncoding: { type: "pkcs8", format: "pem" } });
  try {
    const cert = execFileSync("openssl", ["req", "-x509", "-new", "-sha256", "-days", "1", "-key", "/dev/stdin", "-subj", "/CN=conformance-recorder",
      "-addext", `subjectAltName=${hosts.map(host => `DNS:${host}`).join(",")}`], {
      input: key, stdio: ["pipe", "pipe", "pipe"], env: { PATH: process.env.PATH, TMPDIR: process.env.TMPDIR }, timeout: 10_000,
    });
    return { cert, key };
  } catch { throw new RecordingError("could not create a local Gateway capture certificate with openssl"); }
}

async function openGateway(c: RecordingCase, binaries: string, token: string, credentials: ReturnType<typeof backendCredentials>,
  targets: Record<string, RequestListener>, signal: AbortSignal) {
  const hosts = Object.keys(targets);
  const tls = localGatewayCertificate(hosts);
  const dir = mkdtempSync(join(tmpdir(), "conformance-recorder-"));
  let proxy: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
  const cleanup = async () => {
    try { await proxy?.stop(); }
    finally { rmSync(dir, { recursive: true, force: true }); }
  };
  try {
    const cert = join(dir, "proxy.pem");
    writeFileSync(cert, tls.cert, { mode: 0o600 });
    const authorization = `Basic ${Buffer.from(`recorder:${token}`).toString("base64")}`;
    proxy = await startNativeProviderProxy(Object.fromEntries(hosts.map(host => [`${host}:443`, targets[host]])), { ...tls, authorization });
    const proxyURL = new URL(proxy.url);
    proxyURL.username = "recorder";
    proxyURL.password = token;
    const host = await startPlatformHost({ binaries, gateway, token, key: credentials.key, signal, routeDeadline: "90s", env: {
      ...credentials.env, HTTPS_PROXY: proxyURL.href, NO_PROXY: "127.0.0.1,localhost",
      GATEWAY_TEST_CA_FILE: cert, GODEBUG: "x509usefallbackroots=1",
    }, catalog: stringify({ providers: { backend: credentials.catalog },
      models: { "public/conformance": { name: "Conformance", aliases: ["conformance"], primary: {
        provider: "backend", model: c.backend.model, ...(c.backend.provider === "vertex" ? { publisher: "anthropic" } : {}),
      } } },
    }) });
    const url = new URL(host.namespaceURL);
    return { origin: url.origin, prefix: url.pathname, close: async () => { try { await host.close(); } finally { await cleanup(); } } };
  } catch {
    await cleanup();
    throw new RecordingError("could not start the local Gateway capture host");
  }
}

async function acquire(c: RecordingCase, settings: Settings, credentials: Credentials, secrets: Set<string>) {
  const token = `glsa_${randomUUID()}`;
  secrets.add(token);
  const signal = AbortSignal.timeout(120_000);
  const host = nativeHost(c);
  function target(name: string) {
    if (!settings.localTargets) return new URL(`https://${name}`);
    const url = settings.localTargets[name];
    check(url?.protocol === "http:" && url.hostname === "127.0.0.1", "offline recording requires an explicit loopback target");
    return url;
  }
  const tap = startTap(c, target(host), token, credentials, secrets, signal);
  const oauth = c.backend.provider === "vertex" ? tap.oauth(target(vertexOAuthHost)) : undefined;
  const targets = { [host]: tap.handler, ...(oauth ? { [vertexOAuthHost]: oauth } : {}) };
  const endpoint = c.mode === "direct" ? { ...await listenLocal((req, res) => {
    if (req.url === "/token" && oauth) oauth(req, res);
    else tap.handler(req, res);
  }), prefix: "" } : await openGateway(c, settings.binaries!, token, credentials, targets, signal);
  return withRecordingEndpoint(endpoint.close, async () => {
    const vertex = c.mode === "direct" && c.backend.provider === "vertex"
      ? vertexRecordingClient(c.backend, credentials.env.VERTEX_SERVICE_ACCOUNT_KEY, endpoint.origin, signal) : undefined;
    const native: NativeExchange[] = [];
    const observations: Observation[] = [];
    const [first, ...later] = c.turns;
    let request = first.request;
    for (const [index, turn] of c.turns.entries()) {
      try {
        if (index > 0) request = continueRequest(request, observations[index - 1].result, later[index - 1]);
        checkRequest(c, request);
        screenPublic(request, secrets, "request");
        const streamError = turn.expect?.streamError ?? false;
        tap.begin(request, turn.expect?.nativeStatus ?? 200, streamError);
        let sdkFailure: RecordingError | undefined;
        const observed = await observeSDK(c.api, endpoint.origin, endpoint.prefix, token, request, signal, vertex).catch(error => {
          sdkFailure = transportFailure("official SDK", error);
          return undefined;
        });
        const exchange = tap.finish(sdkFailure, observed?.status);
        const status = turn.expect?.clientStatus ?? 200;
        check(observed?.status === status, "official SDK did not observe the declared HTTP status");
        if (observed.result) checkSDKResult(c.api, observed.result);
        const failedResult = observed.result && "status" in observed.result && observed.result.status === "failed";
        const outcome = status >= 400 ? observed.error?.status === status : streamError ? failedResult || observed.error?.body != null
          : observed.result && !failedResult && !observed.error;
        check(outcome, "official SDK outcome differs from the declared expectation");
        screenPublic(observed, secrets, "SDK observation");
        native.push(exchange);
        observations.push(observed);
      } catch (error) {
        if (error instanceof RecordingError) throw new RecordingError(`${c.name} turn ${index + 1}: ${error.message}`);
        throw error;
      }
    }
    return { c, native, observations };
  });
}

function approvalSummary(cases: RecordingCase[]) {
  const items = cases.map(c => {
    const scope = c.backend.provider === "vertex" ? `/projects/${c.backend.project}/locations/${c.backend.location}` : "";
    const oauth = scope ? ` (OAuth: ${vertexOAuthHost}/token)` : "";
    return `  ${c.name}: ${c.mode} ${c.api} → ${nativeHost(c)}${scope}/${c.backend.model}${oauth}; ${c.turns.length} turn(s), ≤${c.limits.maxOutputTokens} output tokens and ≤${c.limits.maxRequestBytes} request bytes/turn, estimated $${c.limits.estimatedUSD} USD`;
  });
  const total = cases.reduce((sum, c) => sum + c.limits.estimatedUSD, 0);
  return `Recording plan:\n${items.join("\n")}\nEstimated run cost: $${total.toFixed(4)} USD (operator estimate)`;
}

function outputParentIdentity(parent: string) {
  const metadata = lstatSync(parent, { throwIfNoEntry: false, bigint: true });
  return metadata?.isDirectory() && realpathSync(parent) === parent ? `${metadata.dev}:${metadata.ino}` : undefined;
}

function verifyGatewayBinaries(directory: string, revision: string) {
  for (const [name, entrypoint] of [["gateway", "pkg"], ["plugin-host", "test/platformhost/cmd/plugin-host"]]) {
    const binary = join(directory, name);
    check(lstatSync(binary, { throwIfNoEntry: false })?.isFile(), `cannot find the Gateway recording binary: ${name}`);
    let metadata: Set<string>;
    try {
      const output = execFileSync("go", ["version", "-m", binary], {
        encoding: "utf8", env: { PATH: process.env.PATH, GOTOOLCHAIN: "local" }, stdio: ["ignore", "pipe", "pipe"], timeout: 5_000,
      });
      metadata = new Set(output.split("\n").map(line => line.trim()));
    } catch { throw new RecordingError(`cannot inspect the Gateway recording binary: ${name}`); }
    check(metadata.has(`path\tgithub.com/grafana/ai-sdk/ai-gateway/${entrypoint}`) &&
      metadata.has(`build\tvcs.revision=${revision}`) && metadata.has("build\tvcs.modified=false") &&
      (name !== "gateway" || metadata.has("build\t-tags=gatewaytest")), `rebuild ${name} from the clean recording revision with the documented tags`);
  }
}

function snapshotGatewayBinaries(directory: string, revision: string) {
  verifyGatewayBinaries(directory, revision);
  const snapshot = mkdtempSync(join(tmpdir(), "conformance-recording-bin-"));
  try {
    for (const name of ["gateway", "plugin-host"]) {
      const destination = join(snapshot, name);
      copyFileSync(join(directory, name), destination);
      chmodSync(destination, 0o700);
    }
    verifyGatewayBinaries(snapshot, revision);
    return snapshot;
  } catch (error) {
    rmSync(snapshot, { recursive: true, force: true });
    throw error;
  }
}

export function prepareRecordingOutput(output: string) {
  const requested = resolve(output);
  const parent = dirname(requested);
  check(statSync(parent, { throwIfNoEntry: false })?.isDirectory() && !lstatSync(requested, { throwIfNoEntry: false }),
    "recording output must be a fresh directory with an existing parent");
  const root = join(realpathSync(parent), basename(requested));
  check(!/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(root), "recording output or binary path contains control characters");
  const identity = outputParentIdentity(dirname(root));
  check(identity, "recording output parent changed during preflight");
  const version = execFileSync("git", ["rev-parse", "HEAD"], {
    cwd: import.meta.dirname, encoding: "utf8", env: { PATH: process.env.PATH },
  }).trim();
  return { root, identity, version };
}

export function bindRecordingApproval(output: ReturnType<typeof prepareRecordingOutput>, plan: object, summary: string, binaries?: string) {
  const { root, identity, version } = output;
  const digest = createHash("sha256").update(JSON.stringify({ version, root, identity, ...plan, binaries })).digest("hex");
  return { ...output, digest, summary: `${summary}\nOutput: ${root}${binaries ? `\nGateway binaries: ${binaries}` : ""}\nPlan SHA-256: ${digest}` };
}

export function checkRecordingApproval(plan: { digest: string }, approvedPlan?: string) {
  check(approvedPlan === undefined || approvedPlan === plan.digest, "--approve-plan does not match the screened plan; run --preflight again");
  check(!["NODE_DEBUG", "NODE_DEBUG_NATIVE", "SSLKEYLOGFILE", "ANTHROPIC_CUSTOM_HEADERS", "OPENAI_CUSTOM_HEADERS"].some(name => process.env[name]) &&
    ![...process.execArgv, process.env.NODE_OPTIONS ?? ""].some(arg => /--(?:trace-tls|tls-keylog)/.test(arg)),
  "recording does not allow SDK header overrides or transport tracing");
}

export function prepareInboundRecording(raw: string, output: string, binDir?: string) {
  const cases = loadRecordingCases(raw);
  const destination = prepareRecordingOutput(output);
  let binaries: string | undefined;
  if (cases.some(c => c.mode === "gateway")) {
    check(binDir && statSync(binDir, { throwIfNoEntry: false })?.isDirectory(), "gateway recording requires --bin-dir or GATEWAY_RECORD_BIN_DIR");
    binaries = realpathSync(binDir);
  }
  check(!/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(binaries ?? ""), "recording output or binary path contains control characters");
  const destinations = cases.map(c => ({ host: nativeHost(c), ...(c.backend.provider === "vertex" ? { oauth: `${vertexOAuthHost}/token` } : {}) }));
  return { ...bindRecordingApproval(destination, { cases, destinations }, approvalSummary(cases), binaries), cases, binaries };
}

export function verifyRecordingOutput({ root, identity }: ReturnType<typeof prepareRecordingOutput>) {
  check(outputParentIdentity(dirname(root)) === identity, "recording output parent changed after preflight");
  check(!lstatSync(root, { throwIfNoEntry: false }), "recording output was created after preflight");
}

export async function runInboundRecording(raw: string, output: string, approve: (summary: string) => Promise<boolean>, settings: Settings, approvedPlan?: string) {
  const plan = prepareInboundRecording(raw, output, settings.binaries);
  const { root, cases, version, summary, binaries } = plan;
  checkRecordingApproval(plan, approvedPlan);
  for (const c of cases) recordingSDK(c);
  const snapshot = binaries ? snapshotGatewayBinaries(binaries, version) : undefined;
  const captures: Awaited<ReturnType<typeof acquire>>[] = [];
  const secrets = new Set<string>();
  try {
    for (const secret of configuredSecrets(settings.env)) secrets.add(secret);
    screenPublic({ cases, root, binaries }, secrets);
    if (!await approve(summary)) return false;
    verifyRecordingOutput(plan);
    const credentials = cases.map(c => backendCredentials(c, settings.env, secrets));
    for (const [index, c] of cases.entries()) captures.push(await acquire(c, { ...settings, binaries: snapshot }, credentials[index], secrets));
  } finally {
    if (snapshot) rmSync(snapshot, { recursive: true, force: true });
  }
  const files = captures.map(({ c, native, observations }) => {
    const inputs = native.map(({ framing }, i) => `input-${i + 1}.${framing}`);
    const metadata = { api: c.api, mode: c.mode, backend: c.backend, sdk: recordingSDK(c), tool: { name: "record-conformance", version },
      inputs, http: native.map(exchange => exchange.http) };
    const requests = native.map(exchange => JSON.stringify(exchange.request)).join("\n") + "\n";
    native.forEach((exchange, index) => screenExchange(c, exchange, c.turns[index].expect?.streamError ?? false, secrets));
    screenPublic({ observations }, secrets, "SDK observation");
    screenPublic({ metadata, requests }, secrets, "publication");
    return { name: c.name, files: { ...Object.fromEntries(inputs.map((name, index) => [name, native[index].bytes])),
      [acquisitionMetadataFile]: JSON.stringify(metadata, null, 2) + "\n",
      [acquisitionRequestFile]: requests, [acquisitionSDKFile]: JSON.stringify(observations, null, 2) + "\n",
    } };
  });
  publishRecording(plan, files);
  return true;
}

export function publishRecording(plan: ReturnType<typeof prepareRecordingOutput>, files: { name: string; files: Record<string, string | Buffer> }[]) {
  verifyRecordingOutput(plan);
  const { root, identity } = plan;
  const parent = dirname(root);
  const stage = mkdtempSync(join(parent, ".conformance-recording-"));
  try {
    for (const { name, files: entries } of files) {
      const directory = join(stage, name);
      mkdirSync(directory);
      for (const [name, contents] of Object.entries(entries)) writeFileSync(join(directory, name), contents);
    }
    verifyRecordingOutput(plan);
    renameSync(stage, root);
  } finally {
    if (outputParentIdentity(parent) === identity) rmSync(stage, { recursive: true, force: true });
  }
}

export async function recordInbound(path: string, output?: string, preflight?: boolean, approvedPlan?: string, binDir?: string) {
  try {
    check(output, "inbound recording requires --output");
    check(binDir === undefined || isAbsolute(binDir), "--bin-dir must be an absolute path");
    const binaries = binDir ?? process.env.GATEWAY_RECORD_BIN_DIR;
    const raw = readFileSync(path, "utf8");
    if (preflight) {
      check(approvedPlan === undefined, "--preflight cannot be combined with --approve-plan");
      const plan = prepareInboundRecording(raw, output, binaries);
      if (plan.binaries) verifyGatewayBinaries(plan.binaries, plan.version);
      const { cases, root, summary } = plan;
      screenPublic({ cases, root, binaries: plan.binaries }, configuredSecrets(process.env));
      console.log(summary + "\nPreflight only; no requests sent.");
      return;
    }
    check(process.stdin.isTTY || approvedPlan !== undefined, "inbound recording requires --approve-plan or interactive run approval");
    const committed = await runInboundRecording(raw, output, async summary => {
      console.log(summary);
      if (approvedPlan !== undefined) return true;
      const prompt = createInterface({ input: process.stdin, output: process.stdout });
      try { return await prompt.question('Type "record" to approve this run: ') === "record"; }
      finally { prompt.close(); }
    }, { env: process.env, binaries }, approvedPlan);
    console.log(committed ? "Recording saved." : "Not approved; no requests sent.");
  } catch (error) {
    console.error(error instanceof RecordingError ? error.message : "inbound recording failed; no evidence saved");
    process.exitCode = 1;
  }
}
