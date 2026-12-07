import type { APIRequestContext, APIResponse } from '@playwright/test';
import { accountsTest as test, expect } from './fixtures';
import { API_GROUP, API_VERSION } from '../src/constants';

const KEYS = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/coding-agent-keys`;
const KEY_ACCOUNT_PREFIX = 'coding-agent-';
const CREATE_BODY = { agent: 'claude-code' };

type Document = {
  type?: string;
  reason?: string;
  keys?: unknown[];
  creation?: { available: boolean; reason?: string };
};

async function json(response: APIResponse): Promise<Document> {
  expect(response.headers()['content-type']).toContain('application/json');
  return response.json();
}

async function expectPlatformRefusal(response: APIResponse) {
  expect(response.status()).toBe(403);
  const status = await response.json();
  expect(status).toEqual(expect.objectContaining({ status: 'Failure', reason: 'Forbidden', code: 403 }));
  expect(status.type).toBeUndefined();
}

async function keyAccounts(admin: APIRequestContext): Promise<unknown[]> {
  const search = await admin.get(`/api/serviceaccounts/search?query=${KEY_ACCOUNT_PREFIX}`);
  expect(search.status(), await search.text()).toBe(200);
  return (await search.json()).serviceAccounts;
}

test.describe('coding-agent keys', () => {
  test('a Viewer is refused by the platform before the Gateway runs', async ({ pageAs }) => {
    const api = (await pageAs('Viewer')).context().request;
    for (const response of [
      await api.get(KEYS),
      await api.post(KEYS, { data: CREATE_BODY }),
      await api.delete(`${KEYS}/1`),
    ]) {
      expect(response.status()).toBe(403);
      expect((await response.json()).kind).toBe('Status');
    }
  });

  test('an Editor user is told that keys are unsupported without role assignment, and nothing is created', async ({
    pageAs,
    accounts,
  }) => {
    const api = (await pageAs('Editor')).context().request;

    const listed = await api.get(KEYS);
    expect(listed.status(), await listed.text()).toBe(200);
    expect(await json(listed)).toMatchObject({
      keys: [],
      creation: { available: false, reason: 'no_role_assignment' },
    });

    const created = await api.post(KEYS, { data: CREATE_BODY });
    expect(created.status(), await created.text()).toBe(501);
    expect(await json(created)).toMatchObject({ type: 'unsupported', reason: 'no_role_assignment' });

    const revoked = await api.delete(`${KEYS}/1`);
    expect(revoked.status(), await revoked.text()).toBe(404);
    expect(await json(revoked)).toMatchObject({ type: 'not_found' });

    expect(await keyAccounts(accounts.Admin)).toEqual([]);
  });

  test('an invalid request from an Editor user is refused', async ({ pageAs }) => {
    const api = (await pageAs('Editor')).context().request;
    const response = await api.post(KEYS, { data: { agent: 'unknown-agent' } });
    expect(response.status(), await response.text()).toBe(400);
    expect(await json(response)).toMatchObject({ type: 'invalid_request' });
  });

  for (const role of ['Editor', 'Admin'] as const) {
    test(`a ${role} service account passes the platform check and is refused by the Gateway`, async ({ accounts }) => {
      for (const response of [
        await accounts[role].get(KEYS),
        await accounts[role].post(KEYS, { data: CREATE_BODY }),
        await accounts[role].delete(`${KEYS}/1`),
      ]) {
        expect(response.status(), await response.text()).toBe(403);
        expect(await json(response)).toMatchObject({ type: 'forbidden' });
      }
      expect(await keyAccounts(accounts.Admin)).toEqual([]);
    });
  }

  test('a Viewer service account is refused by the platform', async ({ accounts }) => {
    await expectPlatformRefusal(await accounts.Viewer.get(KEYS));
  });

  test('an anonymous caller is refused by the Gateway', async ({ playwright, baseURL }) => {
    const anonymous = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
    const response = await anonymous.get(KEYS);
    expect(response.status(), await response.text()).toBe(403);
    expect(await json(response)).toMatchObject({ type: 'forbidden' });
    await anonymous.dispose();
  });
});
