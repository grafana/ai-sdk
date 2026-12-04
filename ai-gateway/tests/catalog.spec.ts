import type { APIRequestContext, APIResponse } from '@playwright/test';
import { accountsTest as test, expect, ROLES, type Role } from './fixtures';
import { API_GROUP, API_VERSION } from '../src/constants';

const CATALOGS = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/modelcatalogs`;
const SENTINEL = 'e2e-catalog-sentinel-key';
const INLINE_SECRET_NAME = /^inline-[a-z0-9]+$/;

type Secure = Record<string, { create?: string; name?: string; remove?: boolean }>;
type Providers = Record<string, Record<string, unknown>>;

let sequence = 0;

function uniqueName(): string {
  sequence += 1;
  return `e2e-${process.pid}-${Date.now()}-${sequence}`;
}

const twoProviders: Providers = { anthropic: { type: 'anthropic' }, openai: { type: 'openai' } };

function catalog(name: string, providers: Providers, secure?: Secure, annotations?: Record<string, string>) {
  const models: Record<string, unknown> = {};
  for (const provider of Object.keys(providers)) {
    models[`model-${provider}`] = { name: 'Model', primary: { provider, model: 'native' } };
  }
  return {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'ModelCatalog',
    metadata: { name, ...(annotations ? { annotations } : {}) },
    spec: { providers, models },
    ...(secure ? { secure } : {}),
  };
}

function createKeys(providers: Providers): Secure {
  return Object.fromEntries(
    Object.keys(providers).map((provider) => [provider, { create: `${SENTINEL}-${provider}` }])
  );
}

async function expectNoKey(response: APIResponse) {
  expect(await response.text()).not.toContain(SENTINEL);
}

async function create(request: APIRequestContext, body: object): Promise<APIResponse> {
  const response = await request.post(CATALOGS, { data: body });
  await expectNoKey(response);
  return response;
}

async function update(request: APIRequestContext, name: string, body: object): Promise<APIResponse> {
  const response = await request.put(`${CATALOGS}/${name}`, { data: body });
  await expectNoKey(response);
  return response;
}

async function createStored(request: APIRequestContext) {
  const name = uniqueName();
  const response = await create(request, catalog(name, twoProviders, createKeys(twoProviders)));
  expect(response.status(), await response.text()).toBe(201);
  return { name, object: await response.json() };
}

async function expectRefused(response: APIResponse, field: string) {
  expect(response.status(), await response.text()).toBe(400);
  const status = await response.json();
  expect(status.message).toContain('admission hook for ModelCatalog denied the request');
  expect(status.message).toContain(field);
}

test.describe('ModelCatalog', () => {
  test.afterEach(async ({ accounts }) => {
    const list = await accounts.Admin.get(CATALOGS);
    for (const item of (await list.json()).items ?? []) {
      if (item.metadata.name.startsWith(`e2e-${process.pid}-`)) {
        await accounts.Admin.delete(`${CATALOGS}/${item.metadata.name}`);
      }
    }
  });

  test('catalog roles are registered and bound to Viewer and Admin', async ({ accounts }) => {
    const actions = async (role: Role) =>
      Object.keys(await (await accounts[role].get('/api/access-control/user/permissions?reloadcache=true')).json());
    const read = `${API_GROUP}/modelcatalogs:get`;
    const writes = ['create', 'update', 'delete'].map((verb) => `${API_GROUP}/modelcatalogs:${verb}`);
    for (const role of ['Viewer', 'Editor'] as const) {
      const held = await actions(role);
      expect(held).toContain(read);
      for (const write of writes) {
        expect(held).not.toContain(write);
      }
    }
    const admin = await actions('Admin');
    expect(admin).toEqual(expect.arrayContaining([read, ...writes]));

    for (const role of ['Viewer', 'Editor'] as const) {
      expect((await accounts[role].get(CATALOGS)).status()).toBe(200);
      const refused = await create(accounts[role], catalog(uniqueName(), twoProviders, createKeys(twoProviders)));
      expect(refused.status(), await refused.text()).toBe(403);
    }
    const { name } = await createStored(accounts.Admin);
    expect((await accounts.Viewer.get(`${CATALOGS}/${name}`)).status()).toBe(200);
  });

  test('a catalog saves without a folder and refuses one', async ({ accounts }) => {
    const { object } = await createStored(accounts.Admin);
    expect(object.metadata.annotations?.['grafana.app/folder']).toBeUndefined();
    const foldered = await create(
      accounts.Admin,
      catalog(uniqueName(), twoProviders, createKeys(twoProviders), { 'grafana.app/folder': 'e2e-folder' })
    );
    expect(foldered.status(), await foldered.text()).toBeGreaterThanOrEqual(400);
  });

  test('a catalog requires explicit maps even when empty', async ({ accounts }) => {
    for (const spec of [{ models: {} }, { providers: {} }, { providers: {}, models: null }]) {
      const response = await create(accounts.Admin, { ...catalog(uniqueName(), {}), spec });
      expect([400, 422], await response.text()).toContain(response.status());
    }
  });

  test('refuses creating or updating a catalog without providers', async ({ accounts }) => {
    await expectRefused(await create(accounts.Admin, catalog(uniqueName(), {})), 'at least one provider is required');

    const name = uniqueName();
    const single = { anthropic: twoProviders.anthropic };
    const saved = await create(accounts.Admin, {
      ...catalog(name, single, createKeys(single)),
      spec: { providers: single, models: {} },
    });
    expect(saved.status(), await saved.text()).toBe(201);
    const object = await saved.json();
    const refused = await update(accounts.Admin, name, {
      ...catalog(name, {}, { anthropic: { remove: true } }),
      metadata: object.metadata,
    });
    await expectRefused(refused, 'at least one provider is required');
    const stored = await (await accounts.Admin.get(`${CATALOGS}/${name}`)).json();
    expect(stored.spec).toEqual(object.spec);
    expect(stored.secure).toEqual(object.secure);
  });

  test('secure.create stores a secret and reads return names only', async ({ accounts }) => {
    const { name, object } = await createStored(accounts.Admin);
    for (const provider of Object.keys(twoProviders)) {
      expect(Object.keys(object.secure[provider])).toEqual(['name']);
      expect(object.secure[provider].name).toMatch(INLINE_SECRET_NAME);
    }
    expect(object.secure.anthropic.name).not.toBe(object.secure.openai.name);
    const read = await accounts.Viewer.get(`${CATALOGS}/${name}`);
    await expectNoKey(read);
    expect((await read.json()).secure).toEqual(object.secure);
    await expectNoKey(await accounts.Viewer.get(CATALOGS));
  });

  test('an update that omits secure keeps the stored keys', async ({ accounts }) => {
    const { name, object } = await createStored(accounts.Admin);
    const changed = catalog(name, twoProviders);
    changed.spec.models['model-anthropic'] = { name: 'Renamed', primary: { provider: 'anthropic', model: 'native' } };
    const updated = await update(accounts.Admin, name, { ...changed, metadata: object.metadata });
    expect(updated.status(), await updated.text()).toBe(200);
    expect((await updated.json()).secure).toEqual(object.secure);

    const current = await (await accounts.Admin.get(`${CATALOGS}/${name}`)).json();
    const roundTrip = await update(accounts.Admin, name, current);
    expect(roundTrip.status(), await roundTrip.text()).toBe(200);
    expect((await roundTrip.json()).secure).toEqual(object.secure);
  });

  test('saved Bedrock creates, keeps, and replaces one owned secure value without exposing its contents', async ({ accounts }) => {
    const admin = accounts.Admin;
    const name = uniqueName();
    const uri = `${CATALOGS}/${name}`;
    const providers = { aws: { type: 'bedrock', region: 'us-east-2' } };
    const pair = (revision: string) => ({
      accessKeyId: `${SENTINEL}-bedrock-access-${revision}`,
      secretAccessKey: `${SENTINEL}-bedrock-secret-${revision}`,
    });
    const inline = (value: Record<string, unknown>) => ({ aws: { create: JSON.stringify(value) } });
    const readObject = async (response: APIResponse, code: number) => {
      await expectNoKey(response);
      expect(response.status()).toBe(code);
      const object = await response.json();
      expect(object.secure).toEqual({ aws: { name: expect.stringMatching(INLINE_SECRET_NAME) } });
      return object;
    };

    await expectRefused(
      await create(admin, catalog(name, providers, inline({ accessKeyId: pair('invalid').accessKeyId }))),
      'secure.aws.create must contain a Bedrock SigV4 credential bundle'
    );
    for (const useMaxCompletionTokens of [true, false]) {
      await expectRefused(
        await create(admin, catalog(name, { aws: { ...providers.aws, useMaxCompletionTokens } }, inline(pair('invalid-flag')))),
        'providers.aws.useMaxCompletionTokens is not supported for bedrock providers'
      );
    }
    const initial = catalog(name, providers, inline(pair('before')));
    for (const role of ['Viewer', 'Editor'] as const) {
      expect((await create(accounts[role], initial)).status()).toBe(403);
    }
    const created = await readObject(await create(admin, initial), 201);
    expect(created.spec.providers).toEqual(providers);
    const kept = await readObject(await update(admin, name, { ...catalog(name, providers), metadata: created.metadata }), 200);
    expect(kept.secure).toEqual(created.secure);

    const fromRead = await readObject(await accounts.Viewer.get(uri), 200);
    expect(fromRead.secure).toEqual(kept.secure);
    const roundTrip = await readObject(await update(admin, name, fromRead), 200);
    expect(roundTrip.secure).toEqual(created.secure);
    const foreign = await readObject(await create(admin, catalog(uniqueName(), providers, inline(pair('foreign')))), 201);
    await expectRefused(
      await update(admin, name, { ...roundTrip, secure: foreign.secure }),
      'must not reference a secret by name'
    );

    const replacement = inline({ ...pair('after'), sessionToken: `${SENTINEL}-bedrock-session-after` });
    const rotated = await readObject(await update(admin, name, { ...roundTrip, secure: replacement }), 200);
    expect(rotated.secure).not.toEqual(created.secure);
    for (const role of ROLES) {
      const read = await readObject(await accounts[role].get(uri), 200);
      expect(read.secure).toEqual(rotated.secure);
      const list = await accounts[role].get(CATALOGS);
      await expectNoKey(list);
      expect(list.status()).toBe(200);
      expect((await list.json()).items).toEqual(expect.arrayContaining([
        expect.objectContaining({ metadata: expect.objectContaining({ name }), secure: rotated.secure }),
      ]));
    }
    expect((await accounts.Viewer.get(`${uri}/config`)).status()).toBe(403);
    expect((await accounts.Editor.get(`${uri}/config`)).status()).toBe(200);
    expect((await accounts.Editor.get(`${CATALOGS}/${uniqueName()}/config`)).status()).toBe(404);

    const scalar = { aws: { type: 'openai' } };
    const changeType = { ...catalog(name, scalar), metadata: rotated.metadata };
    await expectRefused(await update(admin, name, { ...changeType, secure: rotated.secure }), 'secure.aws.create is required');
    const changed = await readObject(
      await update(admin, name, { ...changeType, secure: { aws: { create: `${SENTINEL}-scalar` } } }),
      200
    );
    const changeBack = { ...catalog(name, providers), metadata: changed.metadata };
    await expectRefused(await update(admin, name, changeBack), 'secure.aws.create is required');
    await readObject(await update(admin, name, { ...changeBack, secure: inline(pair('restored')) }), 200);
  });

  test('removing a key a provider still uses is refused', async ({ accounts }) => {
    const { name, object } = await createStored(accounts.Admin);
    const removed = await update(accounts.Admin, name, {
      ...catalog(name, twoProviders, { openai: { remove: true } }),
      metadata: object.metadata,
    });
    await expectRefused(removed, 'providers.openai requires the secure value secure.openai');

    const withoutOpenAI = { anthropic: twoProviders.anthropic };
    const dropped = await update(accounts.Admin, name, {
      ...catalog(name, withoutOpenAI, { openai: { remove: true } }),
      metadata: object.metadata,
    });
    expect(dropped.status(), await dropped.text()).toBe(200);
    expect(Object.keys((await dropped.json()).secure)).toEqual(['anthropic']);
  });

  test('baseURL and name references are refused', async ({ accounts }) => {
    const endpoint = {
      anthropic: { type: 'anthropic', baseURL: 'https://backend.invalid' },
      openai: { type: 'openai' },
    };
    await expectRefused(
      await create(accounts.Admin, catalog(uniqueName(), endpoint, createKeys(endpoint))),
      'providers.anthropic.baseURL'
    );
    await expectRefused(
      await create(
        accounts.Admin,
        catalog(uniqueName(), twoProviders, {
          anthropic: { create: `${SENTINEL}-anthropic` },
          openai: { name: 'shared-secret' },
        })
      ),
      'secure.openai must not reference a secret by name'
    );

    const { name, object } = await createStored(accounts.Admin);
    const swapped = { anthropic: { name: object.secure.openai.name }, openai: { name: object.secure.anthropic.name } };
    await expectRefused(
      await update(accounts.Admin, name, { ...catalog(name, twoProviders, swapped), metadata: object.metadata }),
      'must not reference a secret by name'
    );
  });

  test('a stored catalog changes nothing on the namespace routes', async ({ accounts }) => {
    await createStored(accounts.Admin);
    for (const role of ROLES) {
      const config = await accounts[role].get(`/apis/${API_GROUP}/${API_VERSION}/namespaces/default/config`);
      expect(config.status()).toBe(200);
      const body = await config.text();
      expect(body).toContain('anthropic/claude-sonnet-5');
      expect(body).not.toContain('model-anthropic');
    }
  });

  test('validator errors never contain key values', async ({ accounts }) => {
    const invalid = [
      catalog(uniqueName(), { Anthropic: { type: 'anthropic' } }, { Anthropic: { create: SENTINEL } }),
      catalog(uniqueName(), { compatible: { type: 'openai-compatible' } }, { compatible: { create: SENTINEL } }),
      catalog(uniqueName(), twoProviders, { anthropic: { create: SENTINEL } }),
      catalog(uniqueName(), twoProviders, { ...createKeys(twoProviders), extra: { create: SENTINEL } }),
    ];
    for (const body of invalid) {
      const response = await create(accounts.Admin, body);
      expect(response.status(), await response.text()).toBeGreaterThanOrEqual(400);
    }
  });
});
