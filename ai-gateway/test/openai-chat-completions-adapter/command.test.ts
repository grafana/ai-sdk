// Synthetic deterministic integration upstreams, not provider recordings.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { accessSync, constants, mkdtempSync, writeFileSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import type { ServerResponse } from 'node:http';
import { createServer } from 'node:https';
import { tmpdir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import OpenAI from 'openai';
import { zodResponseFormat } from 'openai/helpers/zod';
import { z } from 'zod';

const hostRouteDeadlineMs = 10_000;
const firstTextTimeoutMs = 5_000;
const nativeCloseTimeoutMs = 2_000;

function observeNativeStream(callerAbort?: AbortSignal) {
  let closed: Promise<'completed' | 'cancelled' | 'unexpected close'> | undefined;
  let response: ServerResponse | undefined;
  let terminalSent = false;
  return {
    attach(res: ServerResponse) {
      response = res;
      closed = new Promise((resolve) => {
        res.once('close', () => {
          if (terminalSent && res.writableFinished) resolve('completed');
          else if (callerAbort?.aborted && !terminalSent && !res.writableEnded && !res.writableFinished)
            resolve('cancelled');
          else resolve('unexpected close');
        });
      });
    },
    terminal() {
      terminalSent = true;
    },
    assertOpen() {
      assert.ok(response, 'expected an observed native response');
      assert.ok(
        !terminalSent && !response.writableEnded && !response.writableFinished && !response.closed &&
          !response.destroyed && response.socket && !response.socket.destroyed,
        'native response must still be open and unterminated before caller abort'
      );
    },
    async closeOutcome() {
      assert.ok(closed, 'expected an observed native response');
      const timeout = new AbortController();
      try {
        return await Promise.race([
          closed,
          delay(nativeCloseTimeoutMs, undefined, { signal: timeout.signal }).then(() =>
            assert.fail('native response close timed out')
          ),
        ]);
      } finally {
        timeout.abort();
      }
    },
  };
}

test('official JavaScript SDK against platform plugin: Responses, compatible and Anthropic', async (t) => {
  assert.ok(firstTextTimeoutMs + nativeCloseTimeoutMs < hostRouteDeadlineMs, 'abort proof must precede the host deadline');
  const directory = mkdtempSync(join(tmpdir(), 'chat-completions-adapter-js-'));
  const supplied = process.env.AI_SDK_CHAT_CONTRACT_BIN_DIR;
  const binaries = supplied ?? directory;
  const binary = join(binaries, 'gateway');
  const hostBinary = join(binaries, 'plugin-host');
  try {
    assert.ok(isAbsolute(binaries), 'command-contract binary directory must be absolute');
    if (supplied === undefined) {
      execFileSync('bash', [resolve(import.meta.dirname, '../../scripts/build-command-contract.sh'), directory], {
        stdio: 'inherit',
      });
    }
    accessSync(binary, constants.X_OK);
    accessSync(hostBinary, constants.X_OK);
    const cert = join(directory, 'loopback-cert.pem');
    const key = join(directory, 'loopback-key.pem');
    execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '1', '-subj', '/CN=Chat adapter fixture', '-addext', 'subjectAltName=IP:127.0.0.1', '-keyout', key, '-out', cert], { stdio: 'pipe' });
    for (const backend of ['openai', 'openai-compatible', 'anthropic'] as const) {
      await t.test(backend, async () => {
        const requests: Record<string, any>[] = [];
        let failNext = false;
        let emptyArgumentsNext = false;
        let holdNext = false;
        let truncateNext = false;
        let partialNext = false;
        let emptyNext = false;
        let observeNext: ReturnType<typeof observeNativeStream> | undefined;
        const upstream = createServer({ cert: readFileSync(cert), key: readFileSync(key) }, async (req, res) => {
          const chunks: Buffer[] = [];
          for await (const chunk of req) chunks.push(Buffer.from(chunk));
          const body = JSON.parse(Buffer.concat(chunks).toString());
          requests.push(body);
          if (req.url === '/fail/v1/responses') {
            assert.equal(body.store, false);
            assert.equal(body.parallel_tool_calls, false);
            res.writeHead(503, { 'Content-Type': 'application/json' });
            res.end(JSON.stringify({ error: { type: 'server_error', message: 'retry' } }));
            return;
          }
          if (failNext) {
            failNext = false;
            res.writeHead(503, { 'Content-Type': 'application/json' });
            res.end(
              JSON.stringify({ type: 'error', error: { type: 'overloaded_error', message: 'synthetic retryable' } })
            );
            return;
          }
          const isAnthropic = backend === 'anthropic';
          const truncate = truncateNext;
          truncateNext = false;
          const hold = holdNext;
          holdNext = false;
          const observation = observeNext;
          observeNext = undefined;
          observation?.attach(res);
          const emptyArguments = emptyArgumentsNext;
          emptyArgumentsNext = false;
          if (!isAnthropic) assert.equal(body.store, false);
          assert.equal(
            req.url,
            isAnthropic ? '/v1/messages' : backend === 'openai' ? '/v1/responses' : '/v1/chat/completions'
          );
          assert.equal(
            isAnthropic ? req.headers['x-api-key'] : req.headers.authorization,
            isAnthropic ? 'fake-key' : 'Bearer fake-key'
          );
          const tool =
            !!body.tools?.length &&
            !JSON.stringify(body.messages ?? body.input).includes('tool_result') &&
            !JSON.stringify(body.input ?? []).includes('function_call_output') &&
            !(body.messages ?? []).some((m: any) => m.role === 'tool');
          const text = emptyNext ? '' : body.response_format || body.text ? '{"answer":"yes"}' : 'hello';
          emptyNext = false;
          if (backend === 'openai') {
            const item = tool
              ? {
                  id: 'fc_test',
                  type: 'function_call',
                  call_id: 'call_weather',
                  name: 'weather',
                  arguments: '{"city":"Rio"}',
                  status: 'completed',
                }
              : {
                  id: 'msg_test',
                  type: 'message',
                  role: 'assistant',
                  status: 'completed',
                  content: [{ type: 'output_text', text, annotations: [], logprobs: [] }],
                };
            const response = {
              id: 'resp_private',
              object: 'response',
              created_at: 1,
              status: 'completed',
              model: body.model,
              output: [item],
              usage: {
                input_tokens: 3,
                input_tokens_details: { cached_tokens: 1 },
                output_tokens: 2,
                output_tokens_details: { reasoning_tokens: 1 },
                total_tokens: 5,
              },
            };
            if (!body.stream) {
              res.setHeader('Content-Type', 'application/json');
              res.end(JSON.stringify(response));
              return;
            }
            res.setHeader('Content-Type', 'text/event-stream');
            const events: any[] = [
              {
                type: 'response.created',
                response: { id: 'resp_private', model: body.model, created_at: 1, status: 'in_progress', output: [] },
              },
              {
                type: 'response.output_item.added',
                output_index: 0,
                item: tool ? { ...item, arguments: '' } : { ...item, content: [] },
              },
            ];
            if (tool)
              events.push(
                {
                  type: 'response.function_call_arguments.delta',
                  item_id: 'fc_test',
                  output_index: 0,
                  delta: '{"city":"Rio"}',
                },
                {
                  type: 'response.function_call_arguments.done',
                  item_id: 'fc_test',
                  output_index: 0,
                  arguments: '{"city":"Rio"}',
                }
              );
            else
              events.push({
                type: 'response.output_text.delta',
                item_id: 'msg_test',
                output_index: 0,
                content_index: 0,
                delta: text,
                logprobs: [],
              });
            if (!hold) {
              observation?.terminal();
              events.push(
                { type: 'response.output_item.done', output_index: 0, item },
                { type: 'response.completed', response }
              );
            }
            for (const [sequence_number, event] of events.entries())
              res.write(`event: ${event.type}\ndata: ${JSON.stringify({ ...event, sequence_number })}\n\n`);
            if (!hold) res.end();
            return;
          }
          if (isAnthropic) {
            const content = tool
              ? [
                  {
                    type: 'tool_use',
                    id: 'call_weather',
                    name: 'weather',
                    input: emptyArguments ? {} : { city: 'Rio' },
                  },
                ]
              : [{ type: 'text', text: 'hello' }];
            const message = {
              id: 'msg_private',
              type: 'message',
              role: 'assistant',
              model: body.model,
              content,
              stop_reason: tool ? 'tool_use' : 'end_turn',
              stop_sequence: null,
              usage: { input_tokens: 3, output_tokens: 2 },
            };
            if (!body.stream) {
              res.setHeader('Content-Type', 'application/json');
              res.end(JSON.stringify(message));
              return;
            }
            res.setHeader('Content-Type', 'text/event-stream');
            const events: any[] = [
              {
                type: 'message_start',
                message: { ...message, content: [], stop_reason: null, usage: { input_tokens: 3, output_tokens: 0 } },
              },
            ];
            if (tool) {
              events.push({
                type: 'content_block_start',
                index: 0,
                content_block: { type: 'tool_use', id: 'call_weather', name: 'weather', input: {} },
              });
              if (!emptyArguments)
                events.push({
                  type: 'content_block_delta',
                  index: 0,
                  delta: { type: 'input_json_delta', partial_json: '{"city":"Rio"}' },
                });
            } else {
              events.push(
                { type: 'content_block_start', index: 0, content_block: { type: 'text', text: '' } },
                { type: 'content_block_delta', index: 0, delta: { type: 'text_delta', text: 'hello' } }
              );
            }
            events.push(
              { type: 'content_block_stop', index: 0 },
              {
                type: 'message_delta',
                delta: { stop_reason: message.stop_reason, stop_sequence: null },
                usage: { output_tokens: 2 },
              },
              { type: 'message_stop' }
            );
            for (const event of events) {
              res.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
              if (truncate && event.type === 'content_block_delta') break;
            }
            res.end();
            return;
          }
          const partial = partialNext;
          partialNext = false;
          const call = {
            id: 'call_weather',
            type: 'function',
            function: { name: 'weather', arguments: partial ? '{"city":' : '{"city":"Rio"}' },
          };
          const message = tool
            ? { role: 'assistant', content: null, tool_calls: [call] }
            : { role: 'assistant', content: text };
          const finish = partial ? 'length' : tool ? 'tool_calls' : 'stop';
          const base = { id: 'private', created: 1, model: body.model };
          if (!body.stream) {
            res.setHeader('Content-Type', 'application/json');
            res.end(
              JSON.stringify({
                ...base,
                object: 'chat.completion',
                choices: [{ index: 0, message, finish_reason: finish }],
                usage: { prompt_tokens: 3, completion_tokens: 2, total_tokens: 5 },
              })
            );
            return;
          }
          res.setHeader('Content-Type', 'text/event-stream');
          const delta = tool ? { tool_calls: [{ ...call, index: 0 }] } : { content: text };
          const writeChoice = (choice: { index: number; delta: object; finish_reason: string | null }) =>
            res.write(`data: ${JSON.stringify({ ...base, object: 'chat.completion.chunk', choices: [choice] })}\n\n`);
          writeChoice({ index: 0, delta, finish_reason: null });
          if (hold) return;
          observation?.terminal();
          writeChoice({ index: 0, delta: {}, finish_reason: finish });
          res.write(
            `data: ${JSON.stringify({ ...base, object: 'chat.completion.chunk', choices: [], usage: { prompt_tokens: 3, completion_tokens: 2, total_tokens: 5 } })}\n\ndata: [DONE]\n\n`
          );
          res.end();
        });
        await new Promise<void>((r) => upstream.listen(0, '127.0.0.1', r));
        const addr = upstream.address();
        assert.ok(addr && typeof addr !== 'string');
        const baseURL = `https://127.0.0.1:${addr.port}${backend === 'anthropic' ? '' : '/v1'}`;
        const config = join(directory, `${backend}.yaml`);
        const fallbackConfig =
          backend === 'anthropic'
            ? '  public/fallback:\n    name: Fallback\n    primary:\n      provider: local\n      model: claude-sonnet-4-20250514\n    fallback:\n      - provider: local\n        model: claude-3-5-haiku-20241022\n'
            : '';
        const completionProvider =
          backend === 'openai-compatible'
            ? `
  completion:
    type: openai-compatible
    apiKeyEnv: CHAT_COMPLETIONS_ADAPTER_JS_KEY
    baseURL: ${baseURL}
    useMaxCompletionTokens: true
`
            : '';
        const tokenFallback =
          backend === 'openai-compatible'
            ? `
  public/token-fallback:
    name: Token fallback
    primary: { provider: completion, model: reasoning }
    fallback: [{ provider: local, model: legacy }]
`
            : '';
        writeFileSync(
          config,
          `providers:\n  failing:\n    type: openai\n    apiKeyEnv: CHAT_COMPLETIONS_ADAPTER_JS_KEY\n    baseURL: https://127.0.0.1:${addr.port}/fail/v1\n  local:\n    type: ${backend}\n${backend === 'openai-compatible' ? '    providerName: custom-vendor\n' : ''}    apiKeyEnv: CHAT_COMPLETIONS_ADAPTER_JS_KEY\n    baseURL: ${baseURL}\n${completionProvider}models:\n  public/chat:\n    name: Chat\n    primary:\n      provider: local\n      model: ${backend === 'anthropic' ? 'claude-sonnet-4-20250514' : 'gpt-4o-mini'}\n    aliases: [chat]\n  public/mixed:\n    name: Mixed\n    primary:\n      provider: failing\n      model: gpt-4.1\n    fallback:\n      - provider: local\n        model: ${backend === 'anthropic' ? 'claude-sonnet-4-20250514' : 'gpt-4o-mini'}\n${fallbackConfig}${tokenFallback}`
        );
        const env = Object.fromEntries(
          Object.entries(process.env).filter(
            ([key]) => !['GF_PLUGIN_', 'GRAFANA_', 'AGENTO11Y_', 'SIGIL_'].some((prefix) => key.startsWith(prefix))
          )
        );
        const raceReport = `${backend}-race-report`;
        const proc = spawn(
          hostBinary,
          [
            '--plugin',
            binary,
            '--topology',
            'self-hosted',
            '--namespace',
            'stacks-1',
            '--service-account-token',
            'glsa_chat_adapter_test',
            '--route-deadline',
            `${hostRouteDeadlineMs}ms`,
          ],
          {
            env: {
              ...env,
              GF_PLUGIN_MODEL_CATALOG: readFileSync(config, 'utf8'),
              GF_PLUGIN_ACCESS_MODE: 'self-hosted',
              CHAT_COMPLETIONS_ADAPTER_JS_KEY: 'fake-key',
              SSL_CERT_FILE: cert,
              GORACE: `log_path='${join(directory, raceReport)}'`,
            },
            stdio: ['ignore', 'pipe', 'pipe'],
          }
        );
        let stderr = '';
        proc.stderr.on('data', (chunk) => (stderr += chunk));
        const exited = new Promise<number | null>((r) => proc.once('exit', r));
        try {
          const ready = await new Promise<{ url: string; routePrefix: string }>((resolve, reject) => {
            let output = '';
            const timer = setTimeout(() => reject(new Error(`host startup timed out: ${stderr}`)), 30000);
            proc.once('exit', () => {
              clearTimeout(timer);
              reject(new Error(stderr));
            });
            proc.stdout.on('data', (chunk) => {
              output += chunk;
              if (output.includes('\n')) {
                clearTimeout(timer);
                resolve(JSON.parse(output.split('\n')[0]));
              }
            });
          });
          const client = new OpenAI({
            apiKey: 'glsa_chat_adapter_test',
            baseURL: `${ready.url}${ready.routePrefix}/v1`,
            maxRetries: 0,
          });
          const messages: OpenAI.Chat.Completions.ChatCompletionMessageParam[] = [{ role: 'user', content: 'hello' }];
          const unary = await client.chat.completions.create({ model: 'chat', messages });
          assert.equal(unary.model, backend === 'anthropic' ? 'claude-sonnet-4-20250514' : 'gpt-4o-mini');
          assert.equal(
            unary.id,
            backend === 'anthropic' ? 'msg_private' : backend === 'openai' ? 'resp_private' : 'private'
          );
          assert.equal(unary.choices[0].message.content, 'hello');
          assert.equal(unary.usage?.total_tokens, 5);
          if (backend === 'anthropic') {
            const warned = await client.chat.completions.create({ model: 'chat', messages, seed: 7 });
            const ext = (warned as typeof warned & { grafana: { warnings: { type: string; feature: string }[] } })
              .grafana;
            assert.ok(ext.warnings.some((w) => w.type === 'unsupported' && w.feature === 'seed'));
            let seen = false;
            const warningStream = await client.chat.completions.create({
              model: 'chat',
              messages,
              seed: 7,
              stream: true,
            });
            for await (const chunk of warningStream) {
              assert.equal(chunk.id, 'msg_private');
              assert.equal(chunk.model, 'claude-sonnet-4-20250514');
              const extension = (chunk as typeof chunk & { grafana?: { warnings?: { feature: string }[] } }).grafana;
              if (extension?.warnings?.some((w) => w.feature === 'seed')) seen = true;
            }
            assert.ok(seen);
          }
          const tools: OpenAI.Chat.Completions.ChatCompletionTool[] = [
            {
              type: 'function',
              function: {
                name: 'weather',
                parameters: { type: 'object', properties: { city: { type: 'string' } }, required: ['city'] },
              },
            },
          ];
          for (const streaming of [false, true] as const) {
            const before = requests.length;
            if (streaming) {
              const mixed = await client.chat.completions.create({
                model: 'public/mixed',
                messages,
                tools,
                parallel_tool_calls: false,
                stream: true,
              });
              let finished = false;
              for await (const chunk of mixed) {
                assert.equal(
                  chunk.id,
                  backend === 'anthropic' ? 'msg_private' : backend === 'openai' ? 'resp_private' : 'private'
                );
                if (chunk.choices[0]?.finish_reason === 'tool_calls') finished = true;
              }
              assert.ok(finished);
            } else {
              const mixed = await client.chat.completions.create({
                model: 'public/mixed',
                messages,
                tools,
                parallel_tool_calls: false,
              });
              assert.equal(mixed.choices[0].finish_reason, 'tool_calls');
            }
            assert.equal(requests.length, before + 2);
            const native = requests.at(-1)!;
            if (backend === 'anthropic') assert.equal(native.tool_choice.disable_parallel_tool_use, true);
            else {
              assert.equal(native.parallel_tool_calls, false);
              assert.equal(native.store, false);
              assert.ok(!('parallelToolCalls' in native));
            }
          }
          if (backend === 'openai-compatible') {
            for (const [field, limit] of [
              ['max_tokens', 17],
              ['max_completion_tokens', 29],
            ] as const) {
              const params = { model: 'public/token-fallback', messages, [field]: limit };
              const before = requests.length;
              failNext = true;
              const completion = await client.chat.completions.create(params);
              assert.equal(completion.choices[0].message.content, 'hello');
              failNext = true;
              const stream = await client.chat.completions.create({ ...params, stream: true });
              let text = '';
              for await (const chunk of stream) text += chunk.choices[0]?.delta.content ?? '';
              assert.equal(text, 'hello');
              const attempts = requests
                .slice(before)
                .map((body) => [body.model, body.max_completion_tokens, body.max_tokens]);
              assert.deepEqual(attempts, [
                ['reasoning', limit, undefined],
                ['legacy', undefined, limit],
                ['reasoning', limit, undefined],
                ['legacy', undefined, limit],
              ]);
            }
            partialNext = true;
            const partial = await client.chat.completions.create({ model: 'chat', messages, tools });
            assert.equal(partial.choices[0].finish_reason, 'length');
            const partialCall = partial.choices[0].message.tool_calls?.[0];
            assert.ok(partialCall?.type === 'function');
            assert.equal(partialCall.function.arguments, '{"city":');
            partialNext = true;
            const partialStream = await client.chat.completions.create({ model: 'chat', messages, tools, stream: true });
            let argumentsText = '', terminal = '';
            for await (const chunk of partialStream) {
              for (const choice of chunk.choices) {
                argumentsText += choice.delta.tool_calls?.[0]?.function?.arguments ?? '';
                terminal = choice.finish_reason ?? terminal;
              }
            }
            assert.equal(argumentsText, '{"city":');
            assert.equal(terminal, 'length');
            emptyNext = true;
            const empty = await client.chat.completions.create({ model: 'chat', messages });
            assert.equal(empty.choices[0].message.content, '');
            assert.equal(empty.choices[0].finish_reason, 'stop');
          }
          const called = await client.chat.completions.create({ model: 'chat', messages, tools });
          assert.equal(called.choices[0].finish_reason, 'tool_calls');
          assert.equal(called.choices[0].message.tool_calls?.[0].id, 'call_weather');
          const continued = await client.chat.completions.create({
            model: 'chat',
            messages: [
              ...messages,
              called.choices[0].message,
              { role: 'tool', tool_call_id: 'call_weather', content: 'sunny' },
            ],
            tools,
          });
          assert.equal(continued.choices[0].message.content, 'hello');
          for (const withTools of [false, true]) {
            const stream = await client.chat.completions.create({
              model: 'chat',
              messages,
              ...(withTools ? { tools } : {}),
              stream: true,
              stream_options: { include_usage: true },
            });
            let text = '',
              args = '',
              finishes = 0,
              usage = 0;
            for await (const chunk of stream) {
              if (!chunk.choices.length) usage = chunk.usage?.total_tokens ?? 0;
              for (const choice of chunk.choices) {
                text += choice.delta.content ?? '';
                for (const call of choice.delta.tool_calls ?? []) args += call.function?.arguments ?? '';
                if (choice.finish_reason) finishes++;
              }
            }
            assert.equal(finishes, 1);
            assert.equal(usage, 5);
            if (withTools) assert.deepEqual(JSON.parse(args), { city: 'Rio' });
            else assert.equal(text, 'hello');
          }
          const before = requests.length;
          await assert.rejects(
            () => client.chat.completions.create({ model: 'chat', messages, n: 2 }),
            (error) => error instanceof OpenAI.APIError && error.status === 400
          );
          assert.equal(requests.length, before);
          if (backend === 'anthropic') {
            emptyArgumentsNext = true;
            const emptyStream = await client.chat.completions.create({
              model: 'chat',
              messages,
              tools: [
                { type: 'function', function: { name: 'weather', parameters: { type: 'object', properties: {} } } },
              ],
              stream: true,
            });
            const fragments: string[] = [];
            let emptyFinishes = 0;
            for await (const chunk of emptyStream) {
              for (const choice of chunk.choices) {
                for (const call of choice.delta.tool_calls ?? []) {
                  if (call.function?.arguments) fragments.push(call.function.arguments);
                }
                if (choice.finish_reason) {
                  assert.equal(choice.finish_reason, 'tool_calls');
                  emptyFinishes++;
                }
              }
            }
            assert.deepEqual(fragments, ['{}']);
            assert.equal(emptyFinishes, 1);
            failNext = true;
            const count = requests.length;
            const recovered = await client.chat.completions.create({ model: 'public/fallback', messages });
            assert.equal(recovered.model, 'claude-3-5-haiku-20241022');
            assert.equal(recovered.choices[0].message.content, 'hello');
            assert.equal(requests.length, count + 2);
            const toolFallback = await client.chat.completions.create({ model: 'public/fallback', messages, tools });
            assert.equal(toolFallback.choices[0].finish_reason, 'tool_calls');
          }
          if (backend !== 'anthropic') {
            const completion = await client.chat.completions.create({
              model: 'chat',
              messages,
              response_format: {
                type: 'json_schema',
                json_schema: {
                  name: 'answer',
                  strict: true,
                  schema: {
                    type: 'object',
                    properties: { answer: { type: 'string' } },
                    required: ['answer'],
                    additionalProperties: false,
                  },
                },
              },
            });
            assert.deepEqual(JSON.parse(completion.choices[0].message.content!), { answer: 'yes' });
            const parsed = await client.chat.completions.parse({
              model: 'chat', messages,
              response_format: zodResponseFormat(z.object({ answer: z.union([z.string(), z.null()]) }), 'answer'),
            });
            assert.deepEqual(parsed.choices[0].message.parsed, { answer: 'yes' });
            const streamRequest = { model: 'chat', messages, stream: true } as const;
            const normal = observeNativeStream();
            observeNext = normal;
            const beforeNormal = requests.length;
            const completed = await client.chat.completions.create(streamRequest, {
              signal: AbortSignal.timeout(firstTextTimeoutMs),
            });
            let completeText = '';
            for await (const chunk of completed) completeText += chunk.choices[0]?.delta.content ?? '';
            assert.equal(completeText, 'hello');
            assert.equal(await normal.closeOutcome(), 'completed');
            assert.equal(requests.length, beforeNormal + 1);

            holdNext = true;
            const before = requests.length;
            const controller = new AbortController();
            const held = observeNativeStream(controller.signal);
            observeNext = held;
            const startedAt = performance.now();
            const incremental = await client.chat.completions.create(streamRequest, {
              signal: AbortSignal.any([controller.signal, AbortSignal.timeout(firstTextTimeoutMs)]),
            });
            let first = '';
            for await (const chunk of incremental) {
              first += chunk.choices[0]?.delta.content ?? '';
              if (first) {
                assert.equal(first, 'hello');
                held.assertOpen();
                const abortAt = performance.now();
                assert.ok(abortAt - startedAt < firstTextTimeoutMs, 'first text exceeded the request budget');
                controller.abort();
                assert.equal(await held.closeOutcome(), 'cancelled');
                assert.ok(performance.now() - abortAt < nativeCloseTimeoutMs, 'native close exceeded the abort budget');
                break;
              }
            }
            assert.ok(first, 'expected text before caller abort');
            assert.equal(requests.length, before + 1);
            const recovered = await client.chat.completions.create({ model: 'chat', messages });
            assert.equal(recovered.choices[0].message.content, 'hello');
          }
          if (backend === 'anthropic') {
            truncateNext = true;
            const before = requests.length;
            let partial = '';
            await assert.rejects(async () => {
              const failed = await client.chat.completions.create({ model: 'public/fallback', messages, stream: true });
              for await (const chunk of failed) partial += chunk.choices[0]?.delta.content ?? '';
            });
            assert.equal(partial, 'hello');
            assert.equal(requests.length, before + 1, 'fallback must not replay after text is visible');
          }
          assert.ok(!JSON.stringify(unary).includes('fake-key'));
        } catch (error) {
          t.diagnostic(String(error));
          throw error;
        } finally {
          proc.kill('SIGINT');
          const timer = setTimeout(() => proc.kill('SIGKILL'), 10000);
          const code = await exited;
          clearTimeout(timer);
          upstream.closeAllConnections();
          await new Promise<void>((r) => upstream.close(() => r()));
          const reports = readdirSync(directory)
            .filter((name) => name.startsWith(`${raceReport}.`))
            .map((name) => readFileSync(join(directory, name), 'utf8'));
          assert.equal(reports.length, 0, reports.join('\n'));
          assert.equal(code, 0, stderr);
        }
      });
    }
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});
