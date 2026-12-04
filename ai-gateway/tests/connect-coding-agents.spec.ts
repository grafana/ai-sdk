import { randomUUID } from 'node:crypto';
import type { Locator, TestInfo } from '@playwright/test';
import { test, expect, BROWSER_ROLES } from './fixtures';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';

const GATEWAY = `/apis/${API_GROUP}/${API_VERSION}`;
const CATALOGS = `${GATEWAY}/namespaces/default/modelcatalogs`;
const SENTINEL = 'e2e-catalog-sentinel-key-coding-agents';
const LONG_ALIAS_SUFFIX = 'long-model-alias';
const LONG_ALIAS = 'synthetic-'.repeat(17) + LONG_ALIAS_SUFFIX;

async function expectHorizontalFit(target: Locator, label: string, checkContents = false) {
  const bounds = await target.evaluate((element) => {
    const { left, right } = element.getBoundingClientRect();
    return {
      left,
      right,
      viewportWidth: document.documentElement.clientWidth,
      clientWidth: element.clientWidth,
      scrollWidth: element.scrollWidth,
      whiteSpace: getComputedStyle(element).whiteSpace,
      display: getComputedStyle(element).display,
    };
  });
  const geometry = `${label}: ${JSON.stringify(bounds)}`;
  expect(bounds.left, geometry).toBeGreaterThanOrEqual(0);
  expect(bounds.right, geometry).toBeLessThanOrEqual(bounds.viewportWidth + 1);
  if (checkContents) {
    expect(bounds.clientWidth, geometry).toBeGreaterThan(0);
    expect(bounds.scrollWidth, geometry).toBeLessThanOrEqual(bounds.clientWidth + 1);
  }
}

async function attachCapture(content: Locator, testInfo: TestInfo, name: 'desktop-light' | 'desktop-dark' | 'narrow') {
  await expect(content).not.toContainText(SENTINEL);
  const data = await content.screenshot({
    path: `test-results/connect-coding-agents-captures/${name}.png`,
    animations: 'disabled',
  });
  await testInfo.attach(name, { body: data, contentType: 'image/png' });
}

for (const role of BROWSER_ROLES) {
  test(`${role} finds Connect coding agents in app navigation and follows catalog RBAC`, async ({
    page,
    pageAs,
  }, testInfo) => {
    const name = `e2e-agents-${randomUUID()}-synthetic-preview`;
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
              aliases: ['team-balanced', LONG_ALIAS],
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
      const theme = role === 'Viewer' ? 'light' : 'dark';
      await browser.setViewportSize({ width: 1440, height: 1000 });
      await browser.goto(`${prefixRoute(ROUTES.Overview)}?theme=${theme}`);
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
      await expect(browser.locator('body')).toHaveClass(new RegExp(`\\btheme-${theme}\\b`));
      await expect(browser.getByRole('heading', { level: 1, name: 'Connect coding agents', exact: true })).toHaveCount(
        1
      );
      const content = browser.getByTestId('connect-coding-agents');
      const pluginPage = browser.locator('[data-plugin-id="grafana-aigateway-app"]').filter({ has: content });
      await expect(pluginPage.getByRole('heading', { level: 1, name: 'Connect coding agents' })).toBeVisible();
      await expect(content.getByRole('heading', { level: 2 })).toHaveText([
        'Agents',
        'Saved catalog',
        'Connection options',
      ]);
      const catalogPicker = browser.getByRole('combobox', { name: 'Saved model catalog' });
      await catalogPicker.fill(name);
      await browser.getByRole('option', { name, exact: true }).click();
      const model = browser.getByRole('combobox', { name: 'Model ID or alias' });

      if (role === 'Viewer') {
        await expect(browser.getByText('You can read catalogs but not discover their models')).toBeVisible();
        await expect(model).toHaveCount(0);
        expect(requests).toEqual([['GET', CATALOGS]]);
        expect((await browser.request.get(`${catalog}/config`)).status()).toBe(403);
        await attachCapture(pluginPage, testInfo, 'desktop-light');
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
        const url = content.getByText(new URL(catalog, browser.url()).href, { exact: true });
        await expect(url).toBeVisible();
        await attachCapture(pluginPage, testInfo, 'desktop-dark');

        const pi = agents.getByRole('checkbox', { name: 'Pi', exact: true });
        await agents.getByRole('checkbox', { name: 'OpenCode', exact: true }).focus();
        await browser.keyboard.press('Tab');
        await expect(pi).toBeFocused();
        await browser.keyboard.press('Space');
        await expect(pi).not.toBeChecked();
        await browser.keyboard.press('Space');
        await expect(pi).toBeChecked();

        await browser.setViewportSize({ width: 390, height: 900 });
        await model.scrollIntoViewIfNeeded();
        await model.click();
        await expect(model).toHaveAttribute('aria-expanded', 'true');
        await model.fill(LONG_ALIAS_SUFFIX);
        const longOption = browser.getByRole('option', { name: `${LONG_ALIAS} (alias for balanced)`, exact: true });
        await longOption.scrollIntoViewIfNeeded();
        await expect(longOption, 'long alias popup option is visible after scrolling').toBeInViewport({ ratio: 0.95 });
        await expectHorizontalFit(longOption, 'long alias option');
        await longOption.click();
        await expect(model).toHaveValue(`${LONG_ALIAS} (alias for balanced)`);
        const selected = content.getByText(LONG_ALIAS, { exact: true });
        const copyURL = content.getByRole('button', { name: `Copy the URL of ${name}` });
        await expect(selected).toBeVisible();
        await expect(copyURL).toBeVisible();
        await expect(selected).toHaveCSS('white-space', 'normal');
        await expect(url).toHaveCSS('white-space', 'normal');
        await expectHorizontalFit(content, 'page content', true);
        await expectHorizontalFit(agents, 'agent tiles', true);
        await expectHorizontalFit(catalogPicker, 'saved catalog picker');
        await expectHorizontalFit(model, 'model picker');
        await expectHorizontalFit(selected, 'selected model summary', true);
        await expectHorizontalFit(url, 'catalog URL', true);
        await expectHorizontalFit(copyURL, 'copy URL button');
        await browser.setViewportSize({ width: 390, height: 1700 });
        await attachCapture(pluginPage, testInfo, 'narrow');
        await browser.setViewportSize({ width: 1440, height: 1000 });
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
