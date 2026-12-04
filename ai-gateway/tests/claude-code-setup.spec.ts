import { randomUUID } from 'node:crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';
import { expect, test } from './fixtures';

const catalogs = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/modelcatalogs`;
const providerKeySentinel = 'synthetic-claude-preview-provider-key';
const title = { name: 'Claude Code setup' };
const launcher = { name: 'Copy Claude Code launch' };
const access = { name: 'Copy access request for your admin' };

async function createCatalog(request: APIRequestContext, stem: string, selectors?: { id: string; alias: string }) {
  const name = `e2e-claude-${stem}-${randomUUID()}`;
  const response = await request.post(catalogs, {
    data: {
      apiVersion: `${API_GROUP}/${API_VERSION}`,
      kind: 'ModelCatalog',
      metadata: { name },
      spec: {
        providers: { claude: { type: 'anthropic' } },
        models: selectors
          ? {
              [selectors.id]: {
                name: 'Preview model',
                aliases: [selectors.alias],
                primary: { provider: 'claude', model: 'native' },
              },
            }
          : {},
      },
      secure: { claude: { create: providerKeySentinel } },
    },
  });
  expect(response.status(), await response.text()).toBe(201);
  return name;
}

async function chooseCatalog(browser: Page, name: string) {
  const picker = browser.getByRole('region', title).getByRole('combobox', { name: 'Saved model catalog' });
  await picker.click();
  await picker.fill(name);
  await browser.getByRole('option', { name, exact: true }).click();
  await expect(picker).toHaveValue(name);
}

async function readClipboard(browser: Page) {
  return browser.evaluate(() => navigator.clipboard.readText());
}

test('Claude Code hero copies the selected catalog launch and admin request without an inference request', async ({
  page,
  pageAs,
}) => {
  const firstModel = { id: 'provider/claude@v1+preview', alias: 'team-claude' };
  const secondModel = { id: 'another-claude', alias: 'other-team-claude' };
  const first = await createCatalog(page.request, 'first', firstModel);
  try {
    const second = await createCatalog(page.request, 'second', secondModel);
    try {
      const browser = await pageAs('Editor');
      await browser.context().grantPermissions(['clipboard-read', 'clipboard-write']);
      const requests: Array<[string, string]> = [];
      browser.on('request', (request) => {
        const path = new URL(request.url()).pathname;
        if (path.startsWith(`/apis/${API_GROUP}/`)) {
          requests.push([request.method(), path]);
        }
      });
      await browser.goto(prefixRoute(ROUTES.ConnectCodingAgents));
      const hero = browser.getByRole('region', title);
      const models = hero.getByRole('combobox', { name: 'Model ID or alias' });
      await expect(hero.getByRole('combobox', { name: 'Coding agent' })).toHaveValue('claude-code');
      await chooseCatalog(browser, first);
      await expect(hero.getByText(/Preview: stock Claude Code/)).toBeVisible();
      await expect(models).toHaveValue(`${firstModel.id} (model ID)`);
      await hero.getByRole('button', launcher).click();
      const firstURL = new URL(`${catalogs}/${first}`, browser.url()).href;
      await expect.poll(() => readClipboard(browser)).toContain(`ANTHROPIC_BASE_URL='${firstURL}'`);
      const firstLaunch = await readClipboard(browser);
      expect(firstLaunch).toContain(`ANTHROPIC_MODEL='${firstModel.id}'`);
      expect(firstLaunch).toContain(`ANTHROPIC_DEFAULT_HAIKU_MODEL='${firstModel.id}'`);
      expect(firstLaunch).toContain('ANTHROPIC_AUTH_TOKEN="${GRAFANA_SERVICE_ACCOUNT_TOKEN:?');
      expect(firstLaunch).toContain('command claude --safe-mode');
      expect(firstLaunch).not.toContain(providerKeySentinel);
      await models.click();
      const alias = `${firstModel.alias} (alias for ${firstModel.id})`;
      await browser.getByRole('option', { name: alias, exact: true }).click();
      await expect(models).toHaveValue(alias);
      await hero.getByRole('button', launcher).click();
      await expect.poll(() => readClipboard(browser)).toContain(`ANTHROPIC_MODEL='${firstModel.alias}'`);
      expect(await readClipboard(browser)).toContain(`ANTHROPIC_DEFAULT_HAIKU_MODEL='${firstModel.alias}'`);
      await hero.getByRole('button', access).click();
      await expect.poll(() => readClipboard(browser)).toContain(`Catalog URL: ${firstURL}`);
      const adminRequest = await readClipboard(browser);
      expect(adminRequest).toContain('Grafana namespace: default');
      expect(adminRequest).toContain(
        'modelcatalogs/config (model discovery), and modelcatalogs/messages (invoke Messages)'
      );
      expect(adminRequest).not.toContain(providerKeySentinel);
      await hero.getByText('Troubleshoot, revoke access, or undo').click();
      await expect(hero.getByText(/424 — Dependency failed/)).toBeVisible();
      await chooseCatalog(browser, second);
      await expect(models).toHaveValue(`${secondModel.id} (model ID)`);
      await hero.getByRole('button', launcher).click();
      const secondURL = new URL(`${catalogs}/${second}`, browser.url()).href;
      await expect.poll(() => readClipboard(browser)).toContain(`ANTHROPIC_BASE_URL='${secondURL}'`);
      expect(await readClipboard(browser)).toContain(`ANTHROPIC_MODEL='${secondModel.id}'`);
      expect(await readClipboard(browser)).not.toContain(firstModel.alias);
      expect(requests).toEqual([
        ['GET', catalogs],
        ['GET', `${catalogs}/${first}/config`],
        ['GET', `${catalogs}/${second}/config`],
      ]);
    } finally {
      await page.request.delete(`${catalogs}/${second}`);
    }
  } finally {
    await page.request.delete(`${catalogs}/${first}`);
  }
});

test('Claude Code hero with denied discovery or no models never offers a launch', async ({ page, pageAs }) => {
  const denied = await createCatalog(page.request, 'denied', { id: 'unavailable', alias: 'hidden' });
  try {
    const empty = await createCatalog(page.request, 'empty');
    try {
      const browser = await pageAs('Editor');
      await browser.route(`**${catalogs}/${denied}/config`, (route) => route.fulfill({ status: 403 }));
      await browser.goto(prefixRoute(ROUTES.ConnectCodingAgents));
      const hero = browser.getByRole('region', title);
      await chooseCatalog(browser, denied);
      await expect(hero.getByText('Model discovery access needed')).toBeVisible();
      await expect(hero.getByRole('button', launcher)).toHaveCount(0);
      await expect(hero.getByRole('button', access)).toHaveCount(0);
      await chooseCatalog(browser, empty);
      await expect(hero.getByText(/No models were returned/)).toBeVisible();
      await expect(hero.getByRole('button', launcher)).toHaveCount(0);
      await expect(hero.getByRole('button', access)).toHaveCount(0);
    } finally {
      await page.request.delete(`${catalogs}/${empty}`);
    }
  } finally {
    await page.request.delete(`${catalogs}/${denied}`);
  }
});
