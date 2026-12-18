import { execFile, spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { copyFile, mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { parseArgs } from "node:util";
import { downloadArtifact, fileSHA256, stageArtifact } from "./gateway-agent-artifact.mts";
import { agents, codexSandboxMode, marker, maxOutputTokens, maxRequestBytes, maxRequests, openRouterHost, openRouterModel, prompt, readFrames, recordObject, type Agent, type AgentRun } from "./gateway-agent-profiles.mts";
import { createAgentRecorder } from "./gateway-agent-recording.mts";
import { check, RecordingError, screenPublic } from "./inbound-record-case.mts";
import { bindRecordingApproval, checkRecordingApproval, prepareRecordingOutput, publishRecording, verifyRecordingOutput } from "./inbound-record.mts";

const exec = promisify(execFile);
const dockerEnv = { PATH: process.env.PATH, HOME: process.env.HOME };

export function agentContainerArgs(image: string, name: string, sandbox: string, binary: string) {
  check(/^sha256:[a-f0-9]{64}$/.test(image), "agent capture requires an immutable local Docker image ID");
  check(![sandbox, binary].some(path => path.includes(",")), "unsupported Docker mount path");
  return ["run", "--interactive", "--rm", "--name", name, "--pull", "never", "--network", "none", "--user", "65532:65532",
    "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--pids-limit", "128", "--memory", "2g", "--log-driver", "none",
    "--tmpfs", "/tmp:rw,nosuid,nodev,noexec", "--entrypoint", "/usr/bin/env",
    "--mount", `type=bind,src=${sandbox},dst=/opt/sandbox,readonly`, "--mount", `type=bind,src=${binary},dst=/opt/tools,readonly`, image,
    "-i", "PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "TMPDIR=/tmp", "LANG=C.UTF-8", "node", "/opt/sandbox/gateway-agent-sandbox.mts"];
}

export function terminateOnAbort(child: ChildProcessWithoutNullStreams, signal: AbortSignal) {
  const terminate = () => {
    child.kill("SIGKILL");
    child.stdin.destroy();
    child.stdout.destroy();
    child.stderr.destroy();
  };
  signal.addEventListener("abort", terminate, { once: true });
  if (signal.aborted) terminate();
  return () => signal.removeEventListener("abort", terminate);
}

async function removeContainer(name: string) {
  const child = spawn("docker", ["rm", "--force", name], { env: dockerEnv, stdio: ["ignore", "ignore", "pipe"], detached: true,
    signal: AbortSignal.timeout(5_000), killSignal: "SIGKILL" });
  let stderr = "";
  child.stderr.on("data", chunk => { stderr = (stderr + String(chunk)).slice(-4096); });
  child.on("error", () => {});
  const code = await new Promise<number | null>(resolve => child.once("close", resolve));
  check(code !== 126 && !stderr.includes("command policy denied"), "Docker cleanup command policy denied; no retry");
  check(code === 0 || stderr.includes("No such container"), "agent Docker cleanup failed");
}

async function recordSandbox(image: string, sandbox: string, binary: string, input: AgentRun, key: string, operator: AbortSignal) {
  const stop = new AbortController();
  const signal = AbortSignal.any([AbortSignal.timeout(180_000), stop.signal, operator]);
  const recorder = createAgentRecorder(input, key, signal);
  const name = `ai-sdk-1291-${randomUUID()}`;
  const inspected = await exec("docker", ["image", "inspect", "--format", "{{json .}}", image], { env: dockerEnv, timeout: 5_000, killSignal: "SIGKILL", signal });
  const info: unknown = JSON.parse(inspected.stdout);
  check(recordObject(info) && info.Id === image && info.Os === "linux" && info.Architecture === "arm64" && recordObject(info.Config) &&
    !info.Config.Volumes && !info.Config.Healthcheck, "agent capture needs a Linux arm64 image without volumes or a healthcheck");
  signal.throwIfAborted();
  const child = spawn("docker", agentContainerArgs(image, name, sandbox, binary), { env: dockerEnv, stdio: ["pipe", "pipe", "pipe"] });
  const detachCancellation = terminateOnAbort(child, signal);
  const closed = new Promise<number | null>(resolve => child.once("close", resolve));
  const inflight: Promise<void>[] = [];
  let observation: { exit: number | null; marker: boolean; requests: number } | undefined;
  let ready = false;
  let failure: RecordingError | undefined;
  let policyDenied = false;
  child.on("error", () => { failure ??= new RecordingError("agent Docker process failed or timed out"); });
  child.stdin.on("error", () => { failure ??= new RecordingError("agent Docker relay closed"); });
  child.stderr.on("data", chunk => { policyDenied ||= String(chunk).includes("command policy denied"); });
  const write = (value: object) => child.stdin.write(JSON.stringify(value) + "\n");
  write(input);
  let code: number | null | undefined;
  try {
    await readFrames(child.stdout, frame => {
      check(recordObject(frame) && !observation, "invalid agent sandbox observation");
      if (frame.ready === true && !ready) { ready = true; return; }
      if (frame.failed) {
        const detail = ["confinement", "artifact", "version", "listener"].find(value => value === frame.failed) ?? "setup";
        failure ??= new RecordingError(`agent sandbox failed at ${detail}`);
        child.stdin.end();
        return;
      }
      check(ready, "agent sandbox did not verify confinement and version");
      if ("exit" in frame) {
        check((frame.exit === null || typeof frame.exit === "number" && Number.isInteger(frame.exit)) && typeof frame.marker === "boolean" && typeof frame.requests === "number",
          "invalid agent sandbox exit observation");
        observation = { exit: frame.exit, marker: frame.marker, requests: frame.requests };
        child.stdin.end();
        return;
      }
      check(inflight.length < maxRequests, "agent sandbox exceeded the approved request count");
      inflight.push(recorder.forward(frame).then(result => { write(result); }).catch(error => {
        failure ??= error instanceof RecordingError ? error : new RecordingError("agent forwarder failed");
        write({ id: frame.id, status: 502, headers: {}, body: "" });
      }));
    });
    code = await closed;
    await Promise.all(inflight);
    if (policyDenied || code === 126) throw new RecordingError("Docker command policy denied; no retry");
    if (failure) throw failure;
    check(code === 0 && observation, `agent sandbox did not finish (Docker exit ${code}, version checked ${ready}, exchanges ${inflight.length}, exit observed ${Boolean(observation)})`);
    const exchanges = recorder.finish();
    check(observation.requests === exchanges.length, "agent sandbox produced unrecorded requests");
    return { observation, exchanges };
  } catch (error) {
    if (signal.aborted) throw new RecordingError("agent sandbox timed out or was canceled");
    throw error;
  } finally {
    stop.abort();
    detachCancellation();
    const exit = await closed;
    await Promise.allSettled(inflight);
    if (exit !== 0 && exit !== 126 && !policyDenied) await removeContainer(name);
  }
}

async function verifyCheckout(revision: string) {
  const git = async (args: string[]) => (await exec("git", ["-c", "core.fsmonitor=false", ...args], {
    cwd: import.meta.dirname, env: { PATH: process.env.PATH }, timeout: 5_000, killSignal: "SIGKILL",
  })).stdout.trim();
  check(await git(["rev-parse", "HEAD"]) === revision && !await git(["status", "--porcelain"]),
    "agent capture requires the same clean recorder checkout throughout the approved run");
}

export async function publishAgentRecording(plan: ReturnType<typeof prepareRecordingOutput>, files: Parameters<typeof publishRecording>[1],
  operator: AbortSignal, verify = verifyCheckout) {
  operator.throwIfAborted();
  await verify(plan.version);
  operator.throwIfAborted();
  publishRecording(plan, files);
}

async function main(operator: AbortSignal) {
  const { values } = parseArgs({ options: {
    agent: { type: "string" }, artifact: { type: "string" }, download: { type: "string" }, image: { type: "string" },
    output: { type: "string" }, model: { type: "string" }, small: { type: "string" }, preflight: { type: "boolean" }, openrouter: { type: "boolean" },
    "approve-plan": { type: "string" }, "confirm-local-daemon": { type: "boolean" },
  } });
  check(values.agent && Object.hasOwn(agents, values.agent), "select --agent claude, pi, opencode, or codex");
  const agent = values.agent as Agent;
  if (values.download) {
    check(!process.env.OPENROUTER_API_KEY && Object.values(agents).every(profile => !process.env[profile.secret]), "download artifacts without broker credentials");
    await downloadArtifact(agent, values.download);
    console.log("Official release staged; no agent invoked.");
    return;
  }
  const { artifact, image, output } = values;
  check(artifact && image && output && /^sha256:[a-f0-9]{64}$/.test(image), "capture requires --artifact, an immutable --image ID and --output");
  check(values.preflight || values["approve-plan"], "run --preflight or supply --approve-plan");
  check(!values.preflight || !values["approve-plan"], "--preflight cannot be combined with --approve-plan");
  const profile = agents[agent];
  const openRouter = values.openrouter === true;
  check(!openRouter || profile.api === "chat", "OpenRouter capture requires Pi or OpenCode");
  const host = openRouter ? openRouterHost : profile.host;
  const secretName = openRouter ? "OPENROUTER_API_KEY" : profile.secret;
  const model = values.model ?? (openRouter ? openRouterModel : profile.model);
  const small = values.small ?? (openRouter ? agent === "opencode" ? model : "" : profile.small);
  check([model, ...(small ? [small] : [])].every(id => /^[\w][\w.:/-]{0,127}$/.test(id)), "invalid agent model ID");
  const outputIdentity = prepareRecordingOutput(output);
  await verifyCheckout(outputIdentity.version);
  const directory = await mkdtemp(join(tmpdir(), "gateway-agent-1291-"));
  try {
    const binary = join(directory, "agent");
    const artifactIdentity = await stageArtifact(agent, artifact, binary);
    const sandbox = join(directory, "sandbox");
    await mkdir(sandbox, { mode: 0o755 });
    const sources = await Promise.all(["gateway-agent-sandbox.mts", "gateway-agent-profiles.mts"].map(async name => {
      const destination = join(sandbox, name);
      await copyFile(join(import.meta.dirname, name), destination);
      return [name, await fileSHA256(destination)];
    }));
    const forwarder = await Promise.all(["gateway-agent-capture.mts", "gateway-agent-artifact.mts", "gateway-agent-recording.mts", "inbound-record.mts",
      "inbound-record-case.mts", "inbound-record-transport.mts", "replay-response.mts"].map(async name => [name, await fileSHA256(join(import.meta.dirname, name))]));
    const captureSourceSHA256 = createHash("sha256").update(JSON.stringify([...sources, ...forwarder])).digest("hex");
    const identity = { agent, model, small, image, artifact: artifactIdentity, captureSourceSHA256, profile, host, prompt, marker, maxRequests, maxOutputTokens, maxRequestBytes };
    const plan = bindRecordingApproval(outputIdentity, identity,
      `Agent recording: ${agent} ${profile.version} → ${host}\nModels: ${[model, small].filter(Boolean).join(", ")}\nVerified binary: ${artifactIdentity.sha256}\nLocal image: ${image}\nAt most ${maxRequests} requests, ${maxRequestBytes} bytes/request, 180 seconds. Output caps up to ${maxOutputTokens} when specified; provider defaults otherwise.`);
    const key = process.env[secretName];
    const dummy = `capture-dummy-${randomUUID()}`;
    const secrets = new Set([key ?? "", dummy]);
    screenPublic({ identity, root: plan.root }, secrets);
    checkRecordingApproval(plan, values["approve-plan"]);
    await verifyCheckout(plan.version);
    if (values.preflight) { console.log(plan.summary + "\nPreflight only; no requests sent."); return; }
    check(values["confirm-local-daemon"] && !process.env.DOCKER_HOST && !process.env.DOCKER_CONTEXT, "capture requires the approved default local Docker daemon");
    check(key, `agent capture requires brokered ${secretName}`);
    verifyRecordingOutput(plan);
    const { observation, exchanges } = await recordSandbox(image, sandbox, binary, { agent, model, small, dummy, sha256: artifactIdentity.sha256, openRouter }, key, operator);
    const inputs = exchanges.map(({ framing }, i) => `input-${i + 1}.${framing}`);
    const metadata = { agent, version: profile.version, source: host, api: profile.api, model, small, artifact: artifactIdentity, checkoutRevision: plan.version, captureSourceSHA256,
      planSHA256: plan.digest, ...(agent === "codex" ? { codexSandboxMode } : {}), observation, inputs, http: exchanges.map(exchange => ({ ...exchange.http,
        ...(exchange.outputTokenCap !== undefined ? { outputTokenCap: exchange.outputTokenCap } : {}) })) };
    const requests = exchanges.map(exchange => JSON.stringify(exchange.request)).join("\n") + "\n";
    screenPublic({ metadata, requests }, secrets, "publication");
    await publishAgentRecording(plan, [{ name: openRouter ? `${agent}-openrouter` : agent, files: { "agent.json": JSON.stringify(metadata, null, 2) + "\n", "requests.jsonl": requests,
      ...Object.fromEntries(inputs.map((file, i) => [file, exchanges[i].bytes])) } }], operator);
    console.log(`${agent}: saved ${exchanges.length} exchange(s); agent exit ${observation.exit}, task marker ${observation.marker ? "observed" : "not observed"}.`);
  } finally { await rm(directory, { recursive: true, force: true }); }
}

if (import.meta.main) {
  const operator = new AbortController();
  const cancel = () => operator.abort();
  process.on("SIGINT", cancel);
  process.on("SIGTERM", cancel);
  try { await main(operator.signal); }
  catch (error) {
    console.error(error instanceof RecordingError ? error.message : "agent recording failed; no evidence saved");
    process.exitCode = 1;
  } finally {
    process.off("SIGINT", cancel);
    process.off("SIGTERM", cancel);
  }
}
