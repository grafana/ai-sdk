import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { parse } from "yaml";
import { buildModuleEvidence, catalog, command, grafanaSettings, providerRejection, route, routePrefix, StackError, startStack, type Route, type Run } from "./gateway-runtime.mts";
import { redactReplaySecrets } from "./gateway-native-replay.mts";

test("commands fail on exit, timeout, cancellation and excessive output", async () => {
  assert.equal(await command(process.execPath, ["-e", "process.stdout.write('ok')"]), "ok");
  await assert.rejects(command(process.execPath, ["-e", "process.exit(7)"]), /exited 7/);
  await assert.rejects(command(process.execPath, ["-e", "setInterval(() => {}, 1000)"], { timeout: 30 }), /timed out/);
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(command(process.execPath, ["-e", "setInterval(() => {}, 1000)"], { signal: controller.signal }), /canceled/);
  await assert.rejects(command(process.execPath, ["-e", "process.stdout.write('x'.repeat(5*1024*1024))"]), /exceeded limit/);
  assert.equal(await command(process.execPath, ["-e", "process.stderr.write('evidence')"], { includeStderr: true }), "evidence");
});

test("only a successfully spawned subprocess counts as a client invocation", async () => {
  let invoked = 0;
  const onSpawn = () => { invoked++; };
  await assert.rejects(command("missing-gateway-replay-executable", [], { onSpawn }), /ENOENT/);
  assert.equal(invoked, 0);
  await assert.rejects(command(process.execPath, ["-e", "process.exit(7)"], { onSpawn }), /exited 7/);
  assert.equal(invoked, 1);
});

test("module evidence excludes executable and local replacement paths", () => {
  const output = [
    '"/private/tmp/tool \\"quoted\\"/driver"\tgo1.27.4',
    "\tpath\tgithub.com/grafana/ai-sdk/test/conformance/cmd/gateway-client",
    "\tmod\tgithub.com/grafana/ai-sdk/test/conformance\t(devel)",
    "\tdep\tgithub.com/grafana/ai-sdk\tv0.1.0",
    "\t=>\t/private/tmp/work tree\t(devel)\t",
    "\tdep\texample.com/module\tv1.0.0",
    "\t=>\texample.com/replacement\tv1.0.1\th1:checksum",
    "\tbuild\t-ldflags=/private/tmp/compiler-args",
    "\tbuild\tvcs.revision=abc",
    "\tbuild\tGOOS=linux",
  ].join("\n");
  const evidence = buildModuleEvidence(output);
  assert.doesNotMatch(evidence, /private\/tmp|quoted|work tree|ldflags/);
  assert.match(evidence, /\t=>\t<local replacement>\t\(devel\)/);
  assert.match(evidence, /example.com\/replacement\tv1.0.1/);
  assert.match(evidence, /vcs.revision=abc/);
  assert.match(evidence, /GOOS=linux/);
});

test("command captures UTF-8 across subprocess writes", async () => {
  for (const stream of ["stdout", "stderr"]) {
    const output = await command(process.execPath, ["-e", `process.${stream}.write(Buffer.from([0xf0, 0x9f])); setTimeout(() => process.${stream}.write(Buffer.from([0x8c, 0x8d])), 25)`], { includeStderr: true });
    assert.equal(output, "🌍");
  }
});

test("catalog shares one instance per provider and one model per backend model", () => {
  assert.throws(() => route("future/x/go", "future", { model: "m" }, 1), /missing replay\/configuration adapter/);
  const providers = ["anthropic", "openai", "openai-compatible", "bedrock"];
  const routes = providers.flatMap((provider, index) => ["go", "typescript"].map(client => route(`${provider}/recorded/text/${client}`, provider, { model: `${provider}-model` }, 4000 + index)));
  const config = parse(catalog(routes));
  assert.deepEqual(Object.keys(config.providers), providers);
  assert.equal(Object.keys(config.models).length, providers.length);
  for (const [index, provider] of providers.entries()) {
    const backend = config.providers[provider];
    assert.equal(backend.type, provider);
    if (provider === "bedrock") assert.deepEqual(backend, { type: "bedrock", region: "us-east-2" });
    else {
      assert.equal(backend.apiKeyEnv, "GF_PLUGIN_CONFORMANCE_PROVIDER_KEY");
      assert.equal(backend.baseURL, provider === "openai" ? undefined : `http://replay:${4000 + index}${provider === "openai-compatible" ? "/v1" : ""}`);
      if (provider === "openai") assert.equal(routes[index * 2].replayURL, "https://api.openai.com:443/v1");
      assert.equal(backend.providerName, provider === "openai-compatible" ? "openai-compatible" : undefined);
      assert.equal(backend.supportsStructuredOutputs, provider === "openai-compatible" ? true : undefined);
    }
    const modelID = `conformance/${provider}/${provider}-model`;
    assert.deepEqual(config.models[modelID], { name: modelID, primary: { provider, model: `${provider}-model` } });
  }
  assert.throws(() => catalog([route("a/go", "anthropic", { model: "m" }, 1), route("b/go", "anthropic", { model: "m" }, 2)]), /more than one replay URL/);
});

test("catalog admits the union of server fallbacks and skills its fixtures request", () => {
  const anthropic = (providerOptions: Record<string, unknown>, model = "claude") => route("a/go", "anthropic", { model, providerOptions: { anthropic: providerOptions } }, 1);
  const config = parse(catalog([
    anthropic({ fallbacks: [{ model: "b", max_tokens: 1 }, { model: "a" }] }),
    anthropic({ fallbacks: "default" }),
    anthropic({ container: { skills: [{ type: "anthropic", skillId: "pptx" }, { type: "custom", skillId: "s", version: "2" }] } }),
    anthropic({ container: { skills: [{ type: "custom", skillId: "s", version: "1" }] } }),
    anthropic({}),
    anthropic({ fallbacks: "default" }, "other"),
    route("o/go", "openai", { model: "claude", providerOptions: { anthropic: { fallbacks: "default" } } }, 2),
  ]));
  assert.deepEqual(config.models["conformance/anthropic/claude"].primary, {
    provider: "anthropic", model: "claude",
    serverFallbacks: { models: ["a", "b"], allowDefault: true },
    skills: { allow: [{ type: "anthropic", skillId: "pptx" }, { type: "custom", skillId: "s", versions: ["1", "2"] }] },
  });
  assert.deepEqual(config.models["conformance/anthropic/other"].primary, { provider: "anthropic", model: "other", serverFallbacks: { allowDefault: true } });
  assert.deepEqual(config.models["conformance/openai/claude"].primary, { provider: "openai", model: "claude" });
});

test("settings keep the source toggles and replace only the plugin section", () => {
  const source = "; comment\n[feature_toggles]\nappplugins.registerAPIServer = true\n\n[plugin.grafana-aigateway-app]\nmodel_catalog = /dev\nanthropic_api_key = $__env{KEY}\n\n[log]\nlevel = info\n";
  const settings = grafanaSettings(source);
  assert.match(settings, /\[feature_toggles\]\nappplugins.registerAPIServer = true/);
  assert.match(settings, /model_catalog = \$__file\{\/etc\/grafana\/aigateway\/models.yaml\}\naccess_mode = self-hosted\nconformance_provider_key = conformance-backend-key/);
  assert.doesNotMatch(settings, /anthropic_api_key|\/dev/);
  assert.match(settings, /\[log\]\nlevel = info/);
  assert.throws(() => grafanaSettings("[feature_toggles]\n"), /no \[plugin.grafana-aigateway-app\] section/);
});

test("provider rejection needs the plugin startup reason for a configured instance", () => {
  const routes = [route("bedrock/recorded/a/go", "bedrock", { model: "m" }, 1)];
  const line = 'logger=plugin.grafana-aigateway-app level=error msg="gateway plugin failed to start" class=startup_failure reason="config: providers.bedrock.type \\"bedrock\\" is unsupported (want anthropic, openai or openai-compatible)"';
  assert.deepEqual(providerRejection(`before\n${line}\nafter`, routes), { provider: "bedrock", evidence: line });
  assert.equal(providerRejection(line.replace("providers.bedrock", "providers.other"), routes), undefined);
  assert.equal(providerRejection(line.replace("gateway plugin failed to start", "other"), routes), undefined);
  assert.equal(providerRejection("plugin process exited", routes), undefined);
});

function fakeStack(boots: Array<{ running: boolean; logs?: string }>) {
  const calls: string[][] = [];
  let boot = -1;
  const run: Run = async (_file, args) => {
    calls.push(args);
    switch (args[0]) {
      case "run": boot++; return "";
      case "inspect": return JSON.stringify(args[2].includes(".ImageManifestDescriptor") ? runningImage : { Running: boots[boot].running, Status: "", ExitCode: boots[boot].running ? 0 : 1, OOMKilled: false, Error: "" });
      case "logs": return boots[boot].logs ?? "";
      default: return "";
    }
  };
  let catalogIDs: string[] = [];
  const http = (async (input: string | URL | Request) => {
    const path = new URL(String(input)).pathname;
    if (path === "/api/serviceaccounts") return Response.json({ id: 7 });
    if (path === "/api/serviceaccounts/7/tokens") return Response.json({ key: "service-token" });
    if (path === `${routePrefix}/config`) return Response.json({ models: catalogIDs.map(id => ({ id })) });
    return new Response("ok");
  }) as typeof fetch;
  return { calls, run, http, setCatalog: (routes: Route[]) => { catalogIDs = routes.map(r => r.modelID); } };
}

function withPlugin<T>(body: (directory: string) => Promise<T>) {
  const directory = mkdtempSync(join(tmpdir(), "gateway-plugin-"));
  writeFileSync(join(directory, "plugin.json"), "{}");
  return body(directory).finally(() => rmSync(directory, { recursive: true, force: true }));
}

const runningImage = { id: `sha256:${"a".repeat(64)}`, manifest: null };
const stackOptions = {
  image: { requested: "grafana", id: runningImage.id, digests: [], platform: "linux/amd64" as const },
  network: "conformance-test", url: "http://127.0.0.1:43210",
};
const settingsSource = "[feature_toggles]\n[plugin.grafana-aigateway-app]\n";
const routes = [route("anthropic/recorded/a/go", "anthropic", { model: "m" }, 1), route("bedrock/recorded/b/go", "bedrock", { model: "m" }, 2), route("bedrock/recorded/c/go", "bedrock", { model: "n" }, 2)];
const rejectionLog = 'msg="gateway plugin failed to start" reason="config: providers.bedrock.type \\"bedrock\\" is unsupported"';

test("a rejected secret registration leaves no stack staging", async () => {
  const staged = () => readdirSync(tmpdir()).filter(name => name.startsWith("gateway-conformance-stack-")).sort();
  const before = staged();
  await assert.rejects(startStack({
    ...stackOptions, pluginDirectory: ".", settingsSource, provisioningSource: "apps", routes,
    signal: new AbortController().signal, trackSecrets: () => { throw new Error("secret registration failed"); },
    run: async () => assert.fail("unexpected Docker operation"),
  }), /secret registration failed/);
  assert.deepEqual(staged(), before);
});

test("stack drops an explicitly rejected provider and boots once more", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: false, logs: rejectionLog }, { running: true }]);
  fake.setCatalog(routes.slice(0, 1));
  const stack = await startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, signal: new AbortController().signal, run: fake.run, fetch: fake.http });
  try {
    assert.equal(stack.url, "http://127.0.0.1:43210");
    assert.equal(stack.token, "service-token");
    assert.deepEqual(stack.admitted.map(r => r.instance), ["anthropic"]);
    assert.deepEqual([...stack.rejected.keys()], ["bedrock"]);
    assert.deepEqual(stack.boots.map(b => b.outcome), ["rejected bedrock", "ready"]);
    assert.equal(fake.calls.filter(args => args[0] === "run").length, 2);
    const firstRemove = fake.calls.findIndex(args => args[0] === "rm");
    assert.ok(firstRemove > fake.calls.findIndex(args => args[0] === "logs"), "startup logs are read before removal");
    const run = fake.calls.find(args => args[0] === "run")!;
    for (const flag of ["GF_PLUGINS_PREINSTALL_DISABLED=true", "GF_PLUGINS_ALLOW_LOADING_UNSIGNED_PLUGINS=grafana-aigateway-app", "--network", stackOptions.network, "--network-alias", "grafana", "--platform", "linux/amd64", "--pull", "never"]) assert.ok(run.includes(flag), flag);
    assert.equal(run.at(-1), stackOptions.image.id);
    assert.ok(!run.some(arg => ["--publish", "--add-host"].includes(arg) || arg.includes("docker.sock")));
  } finally { await stack.close(); }
  assert.equal(fake.calls.filter(args => args[0] === "rm").length, 2);
}));

test("rejection evidence survives verbose shutdown logs", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: false, logs: `${rejectionLog}\n${"shutdown noise\n".repeat(20_000)}` }, { running: true }]);
  fake.setCatalog(routes.slice(0, 1));
  const stack = await startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, signal: new AbortController().signal, run: fake.run, fetch: fake.http });
  try { assert.deepEqual([...stack.rejected.keys()], ["bedrock"]); } finally { await stack.close(); }
}));

test("unclassified startup exits fail the whole stack with evidence", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: false, logs: "panic: something else" }]);
  await assert.rejects(
    startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, signal: new AbortController().signal, run: fake.run, fetch: fake.http }),
    (error: unknown) => error instanceof StackError && /startup cause unclassified/.test(error.message) && error.evidence.logs === "panic: something else",
  );
  assert.equal(fake.calls.filter(args => args[0] === "rm").length, 1);
}));

test("native replay overrides Docker proxy bypass rules", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  fake.setCatalog(routes);
  const ca = join(pluginDirectory, "fixture-ca.pem");
  writeFileSync(ca, "fixture");
  const native = { proxy: "http://replay:1234", ca, env: { AWS_EC2_METADATA_DISABLED: "true" } };
  const stack = await startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, native, signal: new AbortController().signal, run: fake.run, fetch: fake.http });
  try {
    const run = fake.calls.find(args => args[0] === "run")!;
    for (const item of [
      "GF_PLUGINS_FORWARD_HOST_ENV_VARS=grafana-aigateway-app",
      `HTTPS_PROXY=${native.proxy}`, "NO_PROXY=127.0.0.1,localhost,replay", "SSL_CERT_FILE=/etc/grafana/aigateway/replay-ca.pem", "AWS_EC2_METADATA_DISABLED=true",
    ]) assert.ok(run.includes(item), item);
  } finally { await stack.close(); }
}));

test("filtered replay avoids ambient proxies and probes mounted plugin liveness", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  const selected = routes.slice(0, 1);
  fake.setCatalog(selected);
  let online = true;
  const http: typeof fetch = async (input, init) => {
    if (new URL(String(input)).pathname === `${routePrefix}/config`) {
      assert.deepEqual(init?.headers, { authorization: "Bearer service-token" });
      if (!online) return new Response(null, { status: 503 });
    }
    return fake.http(input, init);
  };
  const stack = await startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes: selected, signal: new AbortController().signal, run: fake.run, fetch: http });
  try {
    const run = fake.calls.find(args => args[0] === "run")!;
    const vars = run.flatMap((arg, index) => arg === "--env" ? [run[index + 1]] : []);
    for (const proxy of ["HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"]) {
      assert.ok(vars.includes(`${proxy}=`), proxy);
    }
    for (const bypass of ["NO_PROXY", "no_proxy"]) assert.ok(vars.includes(`${bypass}=127.0.0.1,localhost,replay`));
    assert.equal(await stack.alive(), true);
    online = false;
    assert.equal(await stack.alive(), false);
  } finally { await stack.close(); }
}));

test("credentials are registered before startup errors are saved", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  const controller = new AbortController();
  const secrets: string[] = [];
  let password = "";
  let basic = "";
  const token = "service-token";
  const run: Run = async (file, args, options) => {
    if (args[0] === "run") {
      const flag = args.find(value => value.startsWith("GF_SECURITY_ADMIN_PASSWORD="));
      password = flag!.slice("GF_SECURITY_ADMIN_PASSWORD=".length);
    }
    if (args[0] === "logs") return `${password} Basic ${basic} Bearer ${token}`;
    return fake.run(file, args, options);
  };
  const http: typeof fetch = async (input, init) => {
    const path = new URL(String(input)).pathname;
    if (path === "/api/serviceaccounts") basic = (init?.headers as Record<string, string>).authorization.slice("Basic ".length);
    if (path === `${routePrefix}/config`) {
      controller.abort();
      throw new Error(`catalog failed with Bearer ${token}`);
    }
    return fake.http(input, init);
  };
  await assert.rejects(
    startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, trackSecrets: (...values) => { secrets.push(...values); }, signal: controller.signal, run, fetch: http }),
    error => {
      assert.ok(error instanceof StackError);
      assert.ok(password && basic);
      const sanitized = redactReplaySecrets(JSON.stringify({ error: error.message, ...error.evidence }), secrets);
      assert.ok(!sanitized.includes(password) && !sanitized.includes(basic) && !sanitized.includes(token));
      assert.match(sanitized, /catalog failed with Bearer <redacted>/);
      return true;
    },
  );
}));

test("stack with every provider rejected does not boot again", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: false, logs: rejectionLog }]);
  const stack = await startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes: routes.slice(1), signal: new AbortController().signal, run: fake.run, fetch: fake.http });
  assert.deepEqual(stack.admitted, []);
  assert.equal(await stack.alive(), false);
  assert.equal(fake.calls.filter(args => args[0] === "run").length, 1);
  await stack.close();
}));

test("an ambiguous container creation failure still removes the named container", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  const run: Run = async (file, args, options) => {
    if (args[0] === "run") { await fake.run(file, args, options); throw new Error("command timed out: docker"); }
    return fake.run(file, args, options);
  };
  await assert.rejects(startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, signal: new AbortController().signal, run, fetch: fake.http }), /timed out/);
  const name = fake.calls.find(args => args[0] === "run")![3];
  assert.ok(fake.calls.some(args => args[0] === "rm" && args.includes(name)));
}));

test("stack launches the pinned index reference and records its verified platform variant", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  const root = `sha256:${"b".repeat(64)}`;
  const requested = `grafana/grafana:nightly@${root}`;
  const image = { ...stackOptions.image, requested, manifestDigest: runningImage.id };
  const actual = { id: root, manifest: { digest: runningImage.id, platform: { os: "linux", architecture: "amd64" } } };
  const run: Run = async (file, args, options) => {
    const response = await fake.run(file, args, options);
    return args[0] === "inspect" && args[2].includes(".ImageManifestDescriptor") ? JSON.stringify(actual) : response;
  };
  fake.setCatalog(routes);
  const stack = await startStack({ ...stackOptions, image, pluginDirectory, settingsSource, provisioningSource: "apps", routes, signal: new AbortController().signal, run, fetch: fake.http });
  try {
    assert.equal(fake.calls.find(args => args[0] === "run")?.at(-1), requested);
    assert.deepEqual(stack.boots, [{ providers: ["anthropic", "bedrock"], outcome: "ready", image: actual }]);
  } finally { await stack.close(); }
}));

test("unexpected running image is retained as failed boot evidence and cleaned up before any probe", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: true }]);
  const boots: import("./gateway-runtime.mts").Stack["boots"] = [];
  const unexpected = { id: `sha256:${"b".repeat(64)}`, manifest: null };
  const run: Run = async (file, args, options) => {
    const response = await fake.run(file, args, options);
    return args[0] === "inspect" && args[2].includes(".ImageManifestDescriptor") ? JSON.stringify(unexpected) : response;
  };
  const http: typeof fetch = async () => assert.fail("Grafana must not be probed before verifying its image");
  await assert.rejects(startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, boots, signal: new AbortController().signal, run, fetch: http }), /running image does not match/);
  assert.deepEqual(boots, [{ providers: ["anthropic", "bedrock"], outcome: "failed", image: unexpected }]);
  const name = fake.calls.find(args => args[0] === "run")![3];
  assert.ok(fake.calls.some(args => args[0] === "rm" && args.includes(name)));
}));

test("cancellation after a rejected boot keeps both boot outcomes and removes the container", () => withPlugin(async pluginDirectory => {
  const fake = fakeStack([{ running: false, logs: rejectionLog }, { running: true, logs: "booting" }]);
  const boots: import("./gateway-runtime.mts").Stack["boots"] = [];
  const controller = new AbortController();
  const http = (async () => { controller.abort(); throw new Error("connection refused"); }) as typeof fetch;
  await assert.rejects(
    startStack({ ...stackOptions, pluginDirectory, settingsSource, provisioningSource: "apps", routes, boots, signal: controller.signal, run: fake.run, fetch: http }),
    (error: unknown) => error instanceof StackError && error.evidence.logs === "startup logs unavailable: canceled",
  );
  assert.deepEqual(boots, [{ providers: ["anthropic", "bedrock"], outcome: "rejected bedrock", image: runningImage }, { providers: ["anthropic"], outcome: "failed", image: runningImage }]);
  assert.equal(fake.calls.filter(args => args[0] === "logs").length, 1);
  assert.equal(fake.calls.filter(args => args[0] === "rm").length, 2);
}));
