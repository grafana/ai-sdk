import { createHash } from 'node:crypto';
import type { APIRequestContext, APIResponse } from '@playwright/test';
import { accountsTest as test, expect, ROLES } from './fixtures';
import { API_GROUP, API_VERSION } from '../src/constants';

const PREFIX = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default`;
const CATALOGS = `${PREFIX}/modelcatalogs`;
const SENTINEL = 'e2e-catalog-sentinel-key';
const KEY_DIGEST_LENGTH = 12;
const ANTHROPIC_MODEL_LIST_HEADERS = { 'aNtHrOpIc-VeRsIoN': '2023-06-01' };
const PROMPT = { prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }], maxOutputTokens: 16 };

let sequence = 0;

function uniqueName(): string {
  sequence += 1;
  return `e2e-routes-${process.pid}-${Date.now()}-${sequence}`;
}

function catalog(name: string, primary: string, key: string) {
  return {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'ModelCatalog',
    metadata: { name },
    spec: {
      providers: { claude: { type: 'anthropic' } },
      models: {
        'team-model': { name: 'Team model', aliases: ['team'], primary: { provider: 'claude', model: primary } },
      },
    },
    secure: { claude: { create: key } },
  };
}

// nativeReply is the text the fake provider answers a native call with: the
// start of the SHA-256 of the key it received, and the backend model.
function nativeReply(key: string, model: string): string {
  return `native ${createHash('sha256').update(key).digest('hex').slice(0, KEY_DIGEST_LENGTH)} ${model}`;
}

function callCatalog(request: APIRequestContext, name: string, modelID: string, streaming: boolean) {
  return request.post(`${CATALOGS}/${name}/language-model`, {
    headers: {
      'ai-language-model-specification-version': '4',
      'ai-language-model-id': modelID,
      'ai-language-model-streaming': String(streaming),
    },
    data: PROMPT,
  });
}

function callCatalogChat(request: APIRequestContext, name: string, stream: boolean) {
  return request.post(`${CATALOGS}/${name}/v1/chat/completions`, {
    data: {
      model: 'team',
      messages: [{ role: 'user', content: 'hi' }],
      max_completion_tokens: 16,
      stream,
      ...(stream ? { stream_options: { include_usage: true } } : {}),
    },
  });
}

function listCatalogModels(request: APIRequestContext, name: string, query = '', headers?: Record<string, string>) {
  return request.get(`${CATALOGS}/${name}/v1/models${query}`, { headers, maxRedirects: 0 });
}

async function replyText(response: APIResponse, streaming: boolean): Promise<string> {
  const body = await response.text();
  expect(body).not.toContain(SENTINEL);
  if (!streaming) {
    return JSON.parse(body)
      .content.filter((part: { type: string }) => part.type === 'text')
      .map((part: { text: string }) => part.text)
      .join('');
  }
  const parts = body
    .split('\n')
    .filter((line) => line.startsWith('data: '))
    .map((line) => JSON.parse(line.slice('data: '.length)));
  expect(parts.at(-1)?.type).toBe('finish');
  return parts
    .filter((part) => part.type === 'text-delta')
    .map((part) => part.delta)
    .join('');
}

// expectStatus checks Grafana's own refusal: a Kubernetes Status, which
// Grafana writes without its type metadata, never a Gateway error document.
async function expectStatus(response: APIResponse, code: number, reason: string) {
  expect(response.status()).toBe(code);
  const status = await response.json();
  expect(status).toEqual(expect.objectContaining({ status: 'Failure', reason, code }));
  expect(status.error).toBeUndefined();
}

test.describe('ModelCatalog routes', () => {
  test.afterEach(async ({ accounts }) => {
    const list = await accounts.Admin.get(CATALOGS);
    for (const item of (await list.json()).items ?? []) {
      if (item.metadata.name.startsWith(`e2e-routes-${process.pid}-`)) {
        await accounts.Admin.delete(`${CATALOGS}/${item.metadata.name}`);
      }
    }
  });

  test('a catalog with a provider but no models lists none and rejects calls as unknown model', async ({
    accounts,
  }) => {
    const name = uniqueName();
    const response = await accounts.Admin.post(CATALOGS, {
      data: {
        apiVersion: `${API_GROUP}/${API_VERSION}`,
        kind: 'ModelCatalog',
        metadata: { name },
        spec: { providers: { claude: { type: 'anthropic' } }, models: {} },
        secure: { claude: { create: SENTINEL } },
      },
    });
    expect(response.status(), await response.text()).toBe(201);
    const config = await accounts.Editor.get(`${CATALOGS}/${name}/config`);
    expect(config.status(), await config.text()).toBe(200);
    expect(await config.json()).toEqual({ models: [] });
    const models = await listCatalogModels(accounts.Editor, name);
    expect(models.status(), await models.text()).toBe(200);
    expect(await models.json()).toEqual({ object: 'list', data: [] });
    const anthropicModels = await listCatalogModels(accounts.Editor, name, '', ANTHROPIC_MODEL_LIST_HEADERS);
    expect(anthropicModels.status(), await anthropicModels.text()).toBe(200);
    expect(await anthropicModels.json()).toEqual({ data: [], first_id: null, has_more: false, last_id: null });
    for (const streaming of [false, true]) {
      const invocation = await callCatalog(accounts.Editor, name, 'team-model', streaming);
      expect(invocation.status(), await invocation.text()).toBe(404);
      expect((await invocation.json()).error.code).toBe('model_not_found');
    }
    const unknown = await accounts.Admin.post(`${CATALOGS}/${name}/available-models?provider=absent`);
    expect(unknown.status(), await unknown.text()).toBe(404);
    expect(await unknown.json()).toEqual({ message: 'provider not found in stored catalog' });
  });

  test('the invoker role is registered and bound to Editor', async ({ accounts }) => {
    const routeActions = ['language-model', 'config', 'chat-completions', 'responses'].map(
      (route) => `${API_GROUP}/modelcatalogs/${route}:get`
    );
    for (const role of ROLES) {
      const held = Object.keys(
        await (await accounts[role].get('/api/access-control/user/permissions?reloadcache=true')).json()
      );
      if (role === 'Viewer') {
        for (const action of routeActions) {
          expect(held).not.toContain(action);
        }
      } else {
        expect(held).toEqual(expect.arrayContaining(routeActions));
      }
    }
  });

  test('Viewers are refused and Editors and Admins discover and invoke a catalog with its key', async ({
    accounts,
  }) => {
    const name = uniqueName();
    const key = `${SENTINEL}-route-first`;
    expect((await accounts.Admin.post(CATALOGS, { data: catalog(name, 'claude-native', key) })).status()).toBe(201);

    await expectStatus(await accounts.Viewer.get(`${CATALOGS}/${name}/config`), 403, 'Forbidden');
    await expectStatus(await callCatalog(accounts.Viewer, name, 'team', false), 403, 'Forbidden');

    for (const role of ['Editor', 'Admin'] as const) {
      const config = await accounts[role].get(`${CATALOGS}/${name}/config`);
      expect(config.status()).toBe(200);
      const document = await config.text();
      expect(document).not.toContain(SENTINEL);
      expect(JSON.parse(document).models).toEqual([
        {
          id: 'team-model',
          name: 'Team model',
          specification: { specificationVersion: 'v4', provider: 'grafana', modelId: 'team-model' },
          gateway: {
            aliases: ['team'],
            primary: { providerInstance: 'claude', provider: 'anthropic', providerModelId: 'claude-native' },
            fallbacks: [],
          },
        },
      ]);
      for (const streaming of [false, true]) {
        const response = await callCatalog(accounts[role], name, 'team', streaming);
        expect(response.status()).toBe(200);
        expect(await replyText(response, streaming)).toBe(nativeReply(key, 'claude-native'));
      }
    }
  });

  test('Editors and Admins list both model formats and Viewers are refused', async ({ accounts }) => {
    const name = uniqueName();
    expect(
      (await accounts.Admin.post(CATALOGS, { data: catalog(name, 'claude-native', `${SENTINEL}-models`) })).status()
    ).toBe(201);

    await expectStatus(await listCatalogModels(accounts.Viewer, name), 403, 'Forbidden');
    await expectStatus(
      await listCatalogModels(accounts.Viewer, name, '', ANTHROPIC_MODEL_LIST_HEADERS),
      403,
      'Forbidden'
    );

    for (const role of ['Editor', 'Admin'] as const) {
      const openAI = await listCatalogModels(accounts[role], name, '?limit=1');
      const openAIBody = await openAI.text();
      expect(openAI.status(), openAIBody).toBe(200);
      expect(openAI.headers()['vary']).toMatch(/\banthropic-version\b/i);
      expect(JSON.parse(openAIBody)).toEqual({
        object: 'list',
        data: ['team', 'team-model'].map((id) => ({ id, object: 'model', created: 0, owned_by: 'grafana-ai-gateway' })),
      });

      const response = await listCatalogModels(accounts[role], name, '?limit=1000', ANTHROPIC_MODEL_LIST_HEADERS);
      const body = await response.text();
      expect(response.status(), body).toBe(200);
      expect(response.headers()['content-type']).toContain('application/json');
      expect(response.headers()['location']).toBeUndefined();
      expect(body).not.toContain(SENTINEL);
      expect(JSON.parse(body)).toMatchObject({
        data: [
          { id: 'team', type: 'model', display_name: 'team' },
          { id: 'team-model', type: 'model', display_name: 'Team model' },
        ],
        first_id: 'team',
        has_more: false,
        last_id: 'team-model',
      });

      const first = await listCatalogModels(accounts[role], name, '?limit=1', ANTHROPIC_MODEL_LIST_HEADERS);
      expect(await first.json()).toMatchObject({ data: [{ id: 'team' }], has_more: true, last_id: 'team' });
      const next = await listCatalogModels(
        accounts[role],
        name,
        '?limit=1&after_id=team',
        ANTHROPIC_MODEL_LIST_HEADERS
      );
      expect(await next.json()).toMatchObject({ data: [{ id: 'team-model' }], has_more: false });
    }

    const invalid = await listCatalogModels(accounts.Editor, name, '?limit=0', ANTHROPIC_MODEL_LIST_HEADERS);
    expect(invalid.status()).toBe(400);
    expect((await invalid.json()).error.type).toBe('invalid_request_error');
  });

  test('catalog Chat uses the decrypted key and the model-invoker grant', async ({ accounts }) => {
    const name = uniqueName();
    const key = `${SENTINEL}-chat`;
    const model = 'claude-sonnet-4-6';
    expect((await accounts.Admin.post(CATALOGS, { data: catalog(name, model, key) })).status()).toBe(201);
    await expectStatus(await callCatalogChat(accounts.Viewer, name, false), 403, 'Forbidden');

    for (const role of ['Editor', 'Admin'] as const) {
      const unary = await callCatalogChat(accounts[role], name, false);
      const body = await unary.text();
      expect(unary.status(), body).toBe(200);
      expect(body).not.toContain(SENTINEL);
      expect(JSON.parse(body)).toMatchObject({
        object: 'chat.completion',
        choices: [{ message: { role: 'assistant', content: nativeReply(key, model) }, finish_reason: 'stop' }],
      });

      const stream = await callCatalogChat(accounts[role], name, true);
      const events = await stream.text();
      expect(stream.status(), events).toBe(200);
      expect(stream.headers()['content-type']).toContain('text/event-stream');
      expect(events).not.toContain(SENTINEL);
      const data = events
        .split('\n')
        .filter((line) => line.startsWith('data: '))
        .map((line) => line.slice(6));
      expect(data.pop()).toBe('[DONE]');
      const chunks = data.map((event) => JSON.parse(event));
      expect(chunks[0]).toMatchObject({ object: 'chat.completion.chunk', choices: [{ delta: { role: 'assistant' } }] });
      expect(chunks.at(-2)?.choices[0]?.finish_reason).toBe('stop');
      expect(chunks.at(-1)).toMatchObject({ choices: [], usage: { prompt_tokens: 1 } });
      expect(chunks.map((chunk) => chunk.choices[0]?.delta.content ?? '').join('')).toBe(nativeReply(key, model));
    }
  });

  test('a catalog edit applies on the next call', async ({ accounts }) => {
    const name = uniqueName();
    const first = `${SENTINEL}-route-before-edit`;
    const second = `${SENTINEL}-route-after-edit`;
    expect((await accounts.Admin.post(CATALOGS, { data: catalog(name, 'claude-native', first) })).status()).toBe(201);
    expect(await replyText(await callCatalog(accounts.Editor, name, 'team', false), false)).toBe(
      nativeReply(first, 'claude-native')
    );

    const stored = await (await accounts.Admin.get(`${CATALOGS}/${name}`)).json();
    const edited = { ...catalog(name, 'claude-edited', second), metadata: stored.metadata };
    expect((await accounts.Admin.put(`${CATALOGS}/${name}`, { data: edited })).status()).toBe(200);
    expect(await replyText(await callCatalog(accounts.Editor, name, 'team', false), false)).toBe(
      nativeReply(second, 'claude-edited')
    );
  });

  test('an unknown catalog is answered by Grafana with a 404 Status', async ({ accounts }) => {
    await expectStatus(await accounts.Editor.get(`${CATALOGS}/e2e-routes-missing/config`), 404, 'NotFound');
    await expectStatus(await callCatalog(accounts.Editor, 'e2e-routes-missing', 'team', false), 404, 'NotFound');
    await expectStatus(await callCatalogChat(accounts.Editor, 'e2e-routes-missing', false), 404, 'NotFound');
    await expectStatus(await listCatalogModels(accounts.Editor, 'e2e-routes-missing'), 404, 'NotFound');
  });

  test('a stored catalog leaves the namespace routes unchanged', async ({ accounts, page }) => {
    const name = uniqueName();
    expect(
      (
        await accounts.Admin.post(CATALOGS, { data: catalog(name, 'claude-native', `${SENTINEL}-route-namespace`) })
      ).status()
    ).toBe(201);
    const config = await page.request.get(`${PREFIX}/config`);
    expect(config.status()).toBe(200);
    const document = await config.text();
    expect(document).toContain('e2e/fake');
    expect(document).not.toContain('team-model');
  });
});
