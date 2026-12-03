import { randomUUID } from 'node:crypto';
import { test, expect, BROWSER_ROLES } from './fixtures';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';

const GATEWAY = `/apis/${API_GROUP}/${API_VERSION}`;
const CATALOGS = `${GATEWAY}/namespaces/default/modelcatalogs`;
const SENTINEL = 'e2e-catalog-sentinel-key-coding-agents';

for (const role of BROWSER_ROLES) {
  test(`${role} finds Connect coding agents in app navigation and follows catalog RBAC`, async ({ page, pageAs }) => {
    const name = `e2e-agents-${randomUUID()}`;
    const catalog = `${CATALOGS}/${name}`;
    const created = await page.request.post(CATALOGS, {
      data: {
        apiVersion: `${API_GROUP}/${API_VERSION}`,
        kind: 'ModelCatalog',
        metadata: { name },
        spec: {
          providers: { claude: { type: 'anthropic' } },
          models: {
            balanced: {
              name: 'Balanced',
              aliases: ['team-balanced'],
              primary: { provider: 'claude', model: 'native' },
            },
          },
        },
        secure: { claude: { create: SENTINEL } },
      },
    });
    expect(created.status(), await created.text()).toBe(201);

    try {
      const browser = await pageAs(role);
      const requests: Array<[string, string]> = [];
      await browser.goto(prefixRoute(ROUTES.Overview));
      await expect(browser.getByRole('heading', { name: 'Model catalogs' })).toBeVisible();
      await expect(browser.getByText(new URL(catalog, browser.url()).href, { exact: true })).toBeVisible();
      browser.on('request', (request) => {
        const path = new URL(request.url()).pathname;
        if (path.startsWith(GATEWAY)) {
          requests.push([request.method(), path]);
        }
      });
      const navigation = browser.getByRole('navigation', { name: 'Navigation', exact: true });
      await navigation.getByRole('button', { name: 'Expand section: AI Gateway', exact: true }).click();
      await navigation.getByRole('link', { name: 'Connect coding agents', exact: true }).click();
      await expect(browser).toHaveURL(new RegExp(`${prefixRoute(ROUTES.ConnectCodingAgents)}$`));
      const catalogPicker = browser.getByRole('combobox', { name: 'Saved model catalog' });
      await catalogPicker.fill(name);
      await browser.getByRole('option', { name, exact: true }).click();
      const model = browser.getByRole('combobox', { name: 'Model ID or alias' });

      if (role === 'Viewer') {
        await expect(browser.getByText('You can read catalogs but not discover their models')).toBeVisible();
        await expect(model).toHaveCount(0);
        expect(requests).toEqual([['GET', CATALOGS]]);
        expect((await browser.request.get(`${catalog}/config`)).status()).toBe(403);
      } else {
        await model.click();
        await expect(browser.getByRole('option', { name: 'balanced (model ID)' })).toBeVisible();
        await browser.getByRole('option', { name: 'team-balanced (alias for balanced)' }).click();
        await expect(model).toHaveValue('team-balanced (alias for balanced)');
        const agents = browser.getByRole('group', { name: 'Coding agents', exact: true });
        for (const agent of ['Claude Code', 'Pi']) {
          await agents.getByText(agent, { exact: true }).click();
          await expect(agents.getByRole('checkbox', { name: agent, exact: true })).toBeChecked();
        }
        await expect(browser.getByText(/Messages setup is not available/)).toBeVisible();
        await expect(browser.getByText(/Chat Completions setup is not available/)).toBeVisible();
        await expect(browser.getByRole('checkbox', { name: 'Codex' })).toBeDisabled();
        await expect(browser.getByText(/requires a Responses endpoint on saved catalogs/)).toBeVisible();
        await expect(browser.getByText(new URL(catalog, browser.url()).href, { exact: true })).toBeVisible();
        expect(requests).toEqual([
          ['GET', CATALOGS],
          ['GET', `${catalog}/config`],
        ]);

        expect((await page.request.delete(catalog)).ok()).toBe(true);
        const refreshed = browser.waitForResponse((response) => new URL(response.url()).pathname === CATALOGS);
        await browser.getByRole('button', { name: 'Refresh catalogs' }).click();
        const response = await refreshed;
        expect(response.ok()).toBe(true);
        const { items = [] } = await response.json();
        if (items.length === 0) {
          await expect(browser.getByText('No saved model catalogs in this namespace.')).toBeVisible();
        } else {
          await catalogPicker.fill(name);
          await expect(browser.getByText('No options found.', { exact: true })).toBeVisible();
          await expect(browser.getByRole('option', { name, exact: true })).toHaveCount(0);
        }
        await expect(model).toHaveCount(0);
        await expect(browser.getByRole('button', { name: `Copy the URL of ${name}` })).toHaveCount(0);
        await expect(browser.getByRole('checkbox', { name: 'Claude Code' })).toBeChecked();
      }
      expect(await browser.content()).not.toContain(SENTINEL);
    } finally {
      await page.request.delete(catalog);
    }
  });
}
