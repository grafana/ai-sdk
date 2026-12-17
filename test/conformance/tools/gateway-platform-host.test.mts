import assert from "node:assert/strict";
import { once } from "node:events";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { getGlobalDispatcher, ProxyAgent, setGlobalDispatcher } from "undici";
import { saveCustomerCatalog, startPlatformHost } from "./gateway-platform-host.mts";

test("saving a test catalog sends synthetic keys directly to loopback", async t => {
  let intercepted = 0;
  const trap = createServer((req, res) => {
    intercepted++;
    req.resume();
    res.writeHead(502).end();
  }).listen(0, "127.0.0.1");
  trap.on("connect", (_, socket) => {
    intercepted++;
    socket.end("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n");
  });
  let body = "";
  let authorization: string | undefined;
  const host = createServer((req, res) => {
    authorization = req.headers.authorization;
    req.setEncoding("utf8");
    req.on("data", part => { body += part; });
    req.once("end", () => res.writeHead(201).end());
  }).listen(0, "127.0.0.1");
  await Promise.all([once(trap, "listening"), once(host, "listening")]);
  const proxyAddress = trap.address();
  const hostAddress = host.address();
  assert.ok(proxyAddress && typeof proxyAddress !== "string" && hostAddress && typeof hostAddress !== "string");
  const proxy = new ProxyAgent(`http://127.0.0.1:${proxyAddress.port}`);
  const previous = getGlobalDispatcher();
  setGlobalDispatcher(proxy);
  t.after(async () => {
    setGlobalDispatcher(previous);
    await proxy.destroy();
    await Promise.all([trap, host].map(server => new Promise<void>(done => server.close(() => done()))));
  });
  const url = `http://127.0.0.1:${hostAddress.port}`;
  const control = await fetch(url, { signal: AbortSignal.timeout(1_000) });
  assert.equal(control.status, 502);
  await control.arrayBuffer();
  assert.equal(intercepted, 1);
  assert.equal(await saveCustomerCatalog(url, "caller-test", "backend-test", {}, t.signal), `${url}/modelcatalogs/customer-conformance`);
  assert.equal(intercepted, 1);
  assert.equal(authorization, "Bearer caller-test");
  assert.deepEqual(JSON.parse(body).secure, { replay: { create: "backend-test" } });
});

test("canceling before platform host readiness stops its detached process group", { timeout: 8_000 }, async () => {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-host-cancel-"));
  const addressFile = join(binaries, "address");
  writeFileSync(join(binaries, "plugin-host"), `#!/usr/bin/env node
const { spawn } = require("node:child_process");
if (process.argv[2] === "serve") {
  const { createServer } = require("node:http");
  const server = createServer((req, res) => res.end("alive"));
  server.listen(0, "127.0.0.1", () => {
    require("node:fs").writeFileSync(${JSON.stringify(addressFile)}, String(server.address().port));
  });
  setTimeout(() => process.exit(0), 5000);
} else {
  const child = spawn(process.execPath, [__filename, "serve"], { stdio: "ignore" });
  child.unref();
  setTimeout(() => process.exit(0), 5000);
}
`, { mode: 0o700 });
  const controller = new AbortController();
  const started = startPlatformHost({ binaries, gateway: binaries, catalog: "", token: "test", key: "test", signal: controller.signal });
  const rejected = assert.rejects(started, /platform host startup canceled/);
  try {
    const wait = AbortSignal.timeout(3_000);
    while (!existsSync(addressFile) || !readFileSync(addressFile, "utf8")) await delay(10, undefined, { signal: wait });
    const url = `http://127.0.0.1:${readFileSync(addressFile, "utf8")}`;
    const check = () => fetch(url, { signal: AbortSignal.timeout(500), headers: { connection: "close" } });
    assert.equal(await (await check()).text(), "alive");
    controller.abort();
    await rejected;
    const stopped = AbortSignal.timeout(1_000);
    while (await check().then(response => response.ok, () => false)) await delay(10, undefined, { signal: stopped });
  } finally {
    controller.abort();
    await rejected.catch(() => {});
    rmSync(binaries, { recursive: true, force: true });
  }
});
