import { generateKeyPairSync, randomUUID } from 'node:crypto';
import type { APIResponse } from '@playwright/test';
import { accountsTest as test, expect } from './fixtures';
import { API_GROUP, API_VERSION } from '../src/constants';

const catalogs = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/modelcatalogs`;
const emailMarker = 'e2e-saved-vertex';
const invalidMarker = 'e2e-malformed-vertex-key';

function credential(label: string) {
  const key = generateKeyPairSync('rsa', { modulusLength: 2048 }).privateKey;
  return JSON.stringify({
    clientEmail: `${emailMarker}-${label}@example.invalid`,
    privateKey: key.export({ type: 'pkcs1', format: 'pem' }),
  });
}

async function safeBody(response: APIResponse, status: number) {
  const body = await response.text();
  expect(body).not.toContain(emailMarker);
  expect(body).not.toContain(invalidMarker);
  expect(body).not.toContain('PRIVATE KEY');
  expect(response.status(), body).toBe(status);
  return JSON.parse(body);
}

test('Grafana authorizes saved Vertex routes and retains only secure names on API reads', async ({ accounts }) => {
  const name = `e2e-vertex-${randomUUID()}`;
  const url = `${catalogs}/${name}`;
  const object = {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'ModelCatalog',
    metadata: { name },
    spec: {
      providers: { gcp: { type: 'vertex', project: 'e2e-saved-project', location: 'global' } },
      models: {
        team: {
          name: 'Team',
          aliases: ['assistant'],
          primary: { provider: 'gcp', publisher: 'anthropic', model: 'claude-sonnet-4-6' },
        },
      },
    },
  };
  const inline = (key: string) => ({ gcp: { create: key } });
  const create = { ...object, secure: inline(credential('first')) };
  await safeBody(await accounts.Editor.post(catalogs, { data: create }), 403);
  for (const field of ['tokenURI', 'token_uri', 'credentialFile', 'publisher']) {
    const provider = { ...object.spec.providers.gcp, [field]: invalidMarker };
    const data = { ...create, spec: { ...object.spec, providers: { gcp: provider } } };
    const refused = await safeBody(await accounts.Admin.post(catalogs, { data }), 400);
    const reason = field === 'publisher' ? 'belongs on the model target' : 'is not supported';
    expect(refused.message).toContain(`providers.gcp.${field} ${reason}`);
  }
  for (const publisher of [undefined, '', 'google']) {
    const team = object.spec.models.team;
    const primary = { ...team.primary, publisher };
    const data = { ...create, spec: { ...object.spec, models: { team: { ...team, primary } } } };
    const refused = await safeBody(await accounts.Admin.post(catalogs, { data }), 400);
    expect(refused.message).toContain('models.team.primary.publisher');
  }
  const saved = await safeBody(await accounts.Admin.post(catalogs, { data: create }), 201);
  try {
    expect(Object.keys(saved.secure.gcp)).toEqual(['name']);
    expect(saved.secure.gcp.name).toMatch(/^inline-/);
    expect((await safeBody(await accounts.Viewer.get(url), 200)).secure).toEqual(saved.secure);
    const list = await safeBody(await accounts.Viewer.get(catalogs), 200);
    expect(list.items).toEqual(
      expect.arrayContaining([expect.objectContaining({ metadata: expect.objectContaining({ name }) })])
    );
    await safeBody(await accounts.Viewer.get(`${url}/config`), 403);
    const discovered = await safeBody(await accounts.Editor.get(`${url}/config`), 200);
    expect(discovered.models).toEqual([
      expect.objectContaining({
        id: 'team',
        gateway: expect.objectContaining({
          primary: {
            providerInstance: 'gcp',
            provider: 'vertex',
            publisher: 'anthropic',
            providerModelId: 'claude-sonnet-4-6',
          },
        }),
      }),
    ]);
    const unknownCall = {
      headers: {
        'ai-language-model-specification-version': '4',
        'ai-language-model-id': 'unknown-saved-model',
        'ai-language-model-streaming': 'false',
      },
      data: { prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }], maxOutputTokens: 16 },
    };
    await safeBody(await accounts.Viewer.post(`${url}/language-model`, unknownCall), 403);
    const unknown = await safeBody(await accounts.Editor.post(`${url}/language-model`, unknownCall), 404);
    expect(unknown.error.code).toBe('model_not_found');

    await safeBody(await accounts.Editor.post(`${url}/health`), 403);
    const health = await safeBody(await accounts.Admin.post(`${url}/health`), 200);
    expect(health).toEqual({
      providers: { gcp: 'ok' },
      models: { team: { primary: 'notChecked', fallback: [] } },
    });
    await safeBody(await accounts.Editor.post(`${url}/available-models?provider=gcp`), 403);
    expect(await safeBody(await accounts.Admin.post(`${url}/available-models?provider=gcp`), 200)).toEqual({
      status: 'ok',
      modelIds: ['claude-sonnet-4-6'],
    });

    const edit = {
      ...object,
      metadata: saved.metadata,
      spec: { ...object.spec, providers: { gcp: { ...object.spec.providers.gcp, serveAllModels: true } } },
    };
    await safeBody(await accounts.Editor.put(url, { data: edit }), 403);
    const retained = await safeBody(await accounts.Admin.put(url, { data: edit }), 200);
    expect(retained.secure).toEqual(saved.secure);
    const hinted = await safeBody(await accounts.Editor.get(`${url}/config`), 200);
    expect(hinted.models).toEqual([
      expect.objectContaining({
        id: 'gcp/anthropic/claude-sonnet-4-6',
        description: 'Anthropic publisher listing; project access not checked',
        gateway: expect.objectContaining({
          primary: {
            providerInstance: 'gcp',
            provider: 'vertex',
            publisher: 'anthropic',
            providerModelId: 'claude-sonnet-4-6',
          },
        }),
      }),
      expect.objectContaining({ id: 'team' }),
    ]);
    await safeBody(
      await accounts.Editor.post(`${url}/language-model`, {
        ...unknownCall,
        headers: { ...unknownCall.headers, 'ai-language-model-id': 'gcp/claude-sonnet-4-6' },
      }),
      404
    );
    const invoked = await safeBody(
      await accounts.Editor.post(`${url}/language-model`, {
        ...unknownCall,
        headers: { ...unknownCall.headers, 'ai-language-model-id': hinted.models[0].id },
      }),
      200
    );
    expect(invoked.content).toContainEqual({ type: 'text', text: 'Invoked discovered Claude Sonnet 4.6' });
    const current = { ...edit, metadata: retained.metadata };
    const refused = await safeBody(
      await accounts.Admin.put(url, { data: { ...current, secure: inline(invalidMarker) } }),
      400
    );
    expect(refused.message).toContain('secure.gcp.create');
    expect((await safeBody(await accounts.Viewer.get(url), 200)).secure).toEqual(saved.secure);
    const rotated = await safeBody(
      await accounts.Admin.put(url, { data: { ...current, secure: inline(credential('rotated')) } }),
      200
    );
    expect(Object.keys(rotated.secure.gcp)).toEqual(['name']);
    expect(rotated.secure.gcp.name).not.toBe(saved.secure.gcp.name);
    expect((await safeBody(await accounts.Viewer.get(url), 200)).secure).toEqual(rotated.secure);
    const afterRotation = await safeBody(await accounts.Editor.get(`${url}/config`), 200);
    expect(afterRotation.models.map((model: { id: string }) => model.id)).toEqual(['team']);
    const refusedListing = await safeBody(await accounts.Admin.post(`${url}/health`), 200);
    expect(refusedListing.providers.gcp).toBe('refused');
    expect(refusedListing.models.team.primary).toBe('notChecked');
    expect(await safeBody(await accounts.Admin.post(`${url}/available-models?provider=gcp`), 200)).toEqual({
      status: 'refused',
      modelIds: [],
    });
    await safeBody(await accounts.Viewer.delete(url), 403);
  } finally {
    const deleted = await accounts.Admin.delete(url);
    expect(deleted.ok()).toBeTruthy();
  }
  await safeBody(await accounts.Viewer.get(url), 404);
});
