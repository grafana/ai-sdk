// Manual check: drives a pinned Codex binary through the Gateway Responses
// route on the plugin test host with a real Anthropic model. Not part of CI.
//
//   CODEX_BIN=/path/to/codex ANTHROPIC_API_KEY=... LIVE_MODEL=claude-opus-4-5 \
//     node codex-live.mjs
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { createServer, request } from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

for (const name of ['CODEX_BIN', 'ANTHROPIC_API_KEY', 'LIVE_MODEL']) {
  assert.ok(process.env[name], `${name} is required`);
}
const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const dir = mkdtempSync(join(tmpdir(), 'codex-live-'));
execFileSync('go', ['build', '-o', join(dir, 'gateway'), './pkg'], { cwd: root, stdio: 'inherit' });
execFileSync('go', ['build', '-o', join(dir, 'plugin-host'), './test/platformhost/cmd/plugin-host'], { cwd: root, stdio: 'inherit' });

const token = 'glsa_codex_live';
const catalog = `providers:
  anthropic:
    type: anthropic
    apiKeyEnv: ANTHROPIC_API_KEY
models:
  codex-live:
    name: Codex live
    primary:
      provider: anthropic
      model: ${process.env.LIVE_MODEL}
`;
const env = Object.fromEntries(
  Object.entries(process.env).filter(([key]) => !['GF_PLUGIN_', 'GRAFANA_'].some((prefix) => key.startsWith(prefix)))
);
const host = spawn(
  join(dir, 'plugin-host'),
  ['--plugin', join(dir, 'gateway'), '--topology', 'self-hosted', '--namespace', 'stacks-1', '--service-account-token', token, '--route-deadline', '120s'],
  { env: { ...env, GF_PLUGIN_MODEL_CATALOG: catalog, GF_PLUGIN_ACCESS_MODE: 'self-hosted' }, stdio: ['ignore', 'pipe', 'ignore'] }
);
const ready = await new Promise((resolve, reject) => {
  let out = '';
  setTimeout(() => reject(new Error('host did not start')), 30000);
  host.stdout.on('data', (chunk) => {
    out += chunk;
    if (out.includes('\n')) resolve(JSON.parse(out.split('\n')[0]));
  });
  host.once('exit', () => reject(new Error('host exited')));
});

const target = new URL(ready.url);
const bodies = [];
const proxy = createServer((req, res) => {
  const chunks = [];
  req.on('data', (chunk) => chunks.push(chunk));
  req.on('end', () => {
    const body = Buffer.concat(chunks);
    bodies.push(body.toString());
    const upstream = request({ host: target.hostname, port: target.port, path: req.url, method: req.method, headers: req.headers }, (reply) => {
      res.writeHead(reply.statusCode, reply.headers);
      reply.pipe(res);
    });
    upstream.end(body);
  });
}).listen(0, '127.0.0.1');
await new Promise((resolve) => proxy.once('listening', resolve));

const home = mkdtempSync(join(dir, 'home-'));
writeFileSync(
  join(home, 'config.toml'),
  `model = "codex-live"
model_provider = "gw"
model_reasoning_effort = "medium"
model_reasoning_summary = "auto"

[model_providers.gw]
name = "Gateway"
base_url = "http://127.0.0.1:${proxy.address().port}${ready.routePrefix}/v1"
env_key = "GW_KEY"
wire_api = "responses"
`
);

async function codex(prompt) {
  const work = mkdtempSync(join(dir, 'work-'));
  writeFileSync(join(work, 'hello.txt'), 'hello\n');
  const child = spawn(
    process.env.CODEX_BIN,
    ['exec', '--skip-git-repo-check', '--dangerously-bypass-approvals-and-sandbox', '-C', work, prompt],
    { env: { ...env, CODEX_HOME: home, GW_KEY: token }, stdio: ['ignore', 'pipe', 'pipe'] }
  );
  let out = '';
  child.stdout.on('data', (chunk) => (out += chunk));
  child.stderr.on('data', (chunk) => (out += chunk));
  const timer = setTimeout(() => child.kill(), 180000);
  const code = await new Promise((resolve) => child.once('exit', resolve));
  clearTimeout(timer);
  assert.equal(code, 0, out.slice(-1500));
  return { out, work };
}

try {
  bodies.length = 0;
  const shell = await codex("Use the shell to append the line 'world' to hello.txt and print the file. Tell me its contents.");
  assert.equal(readFileSync(join(shell.work, 'hello.txt'), 'utf8'), 'hello\nworld\n');
  const requests = bodies.map((body) => JSON.parse(body));
  const types = requests[0].tools.map((tool) => tool.type);
  assert.ok(types.includes('web_search') && types.includes('namespace'), 'default Codex tools were sent');
  const replayed = requests.flatMap((r) => r.input).filter((item) => item.type === 'reasoning' && String(item.encrypted_content ?? '').startsWith('gwr1.'));
  console.log(`shell turn: ${requests.length} requests, ${replayed.length} reasoning envelope(s) replayed`);

  const agent = await codex('Spawn a sub-agent with the spawn_agent tool to read hello.txt and report its contents, wait for it, then tell me what it reported.');
  assert.match(agent.out, /hello/);
  console.log('sub-agent turn: ok');
} finally {
  proxy.close();
  host.kill();
}
