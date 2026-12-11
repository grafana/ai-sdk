import type { APIRequestContext } from '@playwright/test';
import { accountsTest as test, expect } from './fixtures';
import { API_GROUP, API_VERSION } from '../src/constants';

const keys = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/coding-agent-keys`;
const methods = ['GET', 'POST', 'DELETE'];

async function expectRefusal(api: APIRequestContext, status: number, body: object) {
  for (const method of methods) {
    const response = await api.fetch(keys, { method });
    expect(response.status()).toBe(status);
    expect(await response.json()).toMatchObject(body);
  }
}

test.describe('coding-agent key management', () => {
  test('Grafana refuses a user without catalog invoke access', async ({ pageAs }) => {
    const api = (await pageAs('Viewer')).context().request;
    await expectRefusal(api, 403, { status: 'Failure', reason: 'Forbidden', code: 403 });
  });

  test('Gateway refuses a service account that has invoke access', async ({ accounts }) => {
    await expectRefusal(accounts.Editor, 403, { code: 'permission_denied' });
  });

  test('Grafana OSS does not issue a key for a catalog invoker', async ({ pageAs, accounts }) => {
    const api = (await pageAs('Editor')).context().request;
    await expectRefusal(api, 501, { code: 'unsupported' });
    const response = await accounts.Admin.get('/api/serviceaccounts/search?query=coding-agent-');
    expect(response.status()).toBe(200);
    expect((await response.json()).serviceAccounts).toEqual([]);
  });
});
