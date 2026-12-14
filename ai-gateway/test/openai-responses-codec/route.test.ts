// Synthetic deterministic Anthropic upstream, not a provider recording.
// Drives the official JavaScript SDK through the real plugin host and the
// Gateway Responses route.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { test } from 'node:test';
import OpenAI from 'openai';

const token = 'glsa_responses_route_test';

test('official JavaScript SDK through the plugin host Responses route', async (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'responses-route-js-'));
  execFileSync('bash', [resolve(import.meta.dirname, '../../scripts/build-command-contract.sh'), directory], {
    stdio: 'inherit',
  });
  const requests: Record<string, any>[] = [];
  const mismatches: string[] = [];
  const upstream = createServer(async (req, res) => {
    const chunks: Buffer[] = [];
    for await (const chunk of req) chunks.push(Buffer.from(chunk));
    const body = JSON.parse(Buffer.concat(chunks).toString());
    requests.push(body);
    if (req.url !== '/v1/messages' || req.headers['x-api-key'] !== 'fake-key') {
      mismatches.push(`${req.url} with key ${req.headers['x-api-key'] === 'fake-key' ? 'ok' : 'wrong'}`);
      res.writeHead(500).end();
      return;
    }
    const tool = !!body.tools?.length && !JSON.stringify(body.messages).includes('tool_result');
    const message = {
      id: 'msg_1',
      type: 'message',
      role: 'assistant',
      model: 'backend-private',
      stop_reason: null,
      stop_sequence: null,
      usage: { input_tokens: 1, output_tokens: 0 },
    };
    if (!body.stream) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          ...message,
          content: [{ type: 'text', text: 'hello' }],
          stop_reason: 'end_turn',
          usage: { input_tokens: 1, output_tokens: 2 },
        })
      );
      return;
    }
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    const event = (name: string, data: unknown) => res.write(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`);
    event('message_start', { type: 'message_start', message: { ...message, content: [] } });
    if (tool) {
      event('content_block_start', {
        type: 'content_block_start',
        index: 0,
        content_block: { type: 'tool_use', id: 'toolu_1', name: 'lookup', input: {} },
      });
      for (const partial of ['{"city":', '"Oslo"}']) {
        event('content_block_delta', {
          type: 'content_block_delta',
          index: 0,
          delta: { type: 'input_json_delta', partial_json: partial },
        });
      }
    } else {
      event('content_block_start', {
        type: 'content_block_start',
        index: 0,
        content_block: { type: 'text', text: '' },
      });
      for (const text of ['first', 'second']) {
        event('content_block_delta', {
          type: 'content_block_delta',
          index: 0,
          delta: { type: 'text_delta', text },
        });
      }
    }
    event('content_block_stop', { type: 'content_block_stop', index: 0 });
    event('message_delta', {
      type: 'message_delta',
      delta: { stop_reason: tool ? 'tool_use' : 'end_turn', stop_sequence: null },
      usage: { output_tokens: 3 },
    });
    event('message_stop', { type: 'message_stop' });
    res.end();
  });
  await new Promise<void>((r) => upstream.listen(0, '127.0.0.1', r));
  const address = upstream.address();
  assert.ok(address && typeof address !== 'string');
  const catalog = `providers:
  local:
    type: anthropic
    apiKeyEnv: RESPONSES_ROUTE_JS_KEY
    baseURL: http://127.0.0.1:${address.port}
models:
  public:
    name: Public
    primary:
      provider: local
      model: backend-private
`;
  const env = Object.fromEntries(
    Object.entries(process.env).filter(
      ([key]) => !['GF_PLUGIN_', 'GRAFANA_', 'AGENTO11Y_', 'SIGIL_'].some((prefix) => key.startsWith(prefix))
    )
  );
  const host = spawn(
    join(directory, 'plugin-host'),
    [
      '--plugin',
      join(directory, 'gateway'),
      '--topology',
      'self-hosted',
      '--namespace',
      'stacks-1',
      '--service-account-token',
      token,
      '--route-deadline',
      '10s',
    ],
    {
      env: {
        ...env,
        GF_PLUGIN_MODEL_CATALOG: catalog,
        GF_PLUGIN_ACCESS_MODE: 'self-hosted',
        RESPONSES_ROUTE_JS_KEY: 'fake-key',
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    }
  );
  let stderr = '';
  host.stderr.on('data', (chunk) => (stderr += chunk));
  try {
    const ready = await new Promise<{ url: string; routePrefix: string }>((resolve, reject) => {
      let output = '';
      const timer = setTimeout(() => reject(new Error(`host startup timed out: ${stderr}`)), 30000);
      host.once('exit', () => {
        clearTimeout(timer);
        reject(new Error(stderr));
      });
      host.stdout.on('data', (chunk) => {
        output += chunk;
        if (output.includes('\n')) {
          clearTimeout(timer);
          resolve(JSON.parse(output.split('\n')[0]));
        }
      });
    });
    const client = new OpenAI({ apiKey: token, baseURL: `${ready.url}${ready.routePrefix}/v1`, maxRetries: 0 });

    await t.test('unary', async () => {
      const response = await client.responses.create({ model: 'public', input: 'hi', store: false });
      assert.equal(response.status, 'completed');
      assert.equal(response.output_text, 'hello');
    });

    await t.test('streaming', async () => {
      const stream = await client.responses.create({ model: 'public', input: 'hi', store: false, stream: true });
      let text = '';
      let completed = false;
      for await (const event of stream) {
        if (event.type === 'response.output_text.delta') text += event.delta;
        if (event.type === 'response.completed') completed = true;
      }
      assert.equal(text, 'firstsecond');
      assert.ok(completed);
    });

    await t.test('tool call and continuation', async () => {
      const tools: OpenAI.Responses.Tool[] = [
        {
          type: 'function',
          name: 'lookup',
          strict: false,
          parameters: { type: 'object', properties: { city: { type: 'string' } } },
        },
      ];
      const first = await client.responses.create({ model: 'public', input: 'weather?', tools, store: false, stream: true });
      let call: OpenAI.Responses.ResponseFunctionToolCall | undefined;
      for await (const event of first) {
        if (event.type === 'response.completed') {
          call = event.response.output.find((item) => item.type === 'function_call');
        }
      }
      assert.ok(call);
      assert.equal(call.name, 'lookup');
      assert.deepEqual(JSON.parse(call.arguments), { city: 'Oslo' });

      const second = await client.responses.create({
        model: 'public',
        input: [
          { role: 'user', content: 'weather?' },
          { type: 'function_call', call_id: call.call_id, name: call.name, arguments: call.arguments },
          { type: 'function_call_output', call_id: call.call_id, output: 'sunny, 21C' },
        ],
        tools,
        store: false,
      });
      assert.equal(second.output_text, 'hello');
      const sent = JSON.stringify(requests.at(-1)?.messages);
      assert.match(sent, /tool_use/);
      assert.match(sent, /tool_result/);
      assert.match(sent, /sunny, 21C/);
    });

    await t.test('store is required', async () => {
      await assert.rejects(client.responses.create({ model: 'public', input: 'hi' }), (error: any) => {
        assert.equal(error.status, 400);
        assert.equal(error.param, 'store');
        return true;
      });
    });

    await t.test('the upstream saw the configured URL and key', () => {
      assert.deepEqual(mismatches, []);
    });
  } finally {
    host.kill();
    upstream.close();
    rmSync(directory, { recursive: true, force: true });
  }
});
