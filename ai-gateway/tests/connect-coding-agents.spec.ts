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
    const survivor = `e2e-agents-${randomUUID()}-replacement`;
    const save = (name: string) =>
      page.request.post(CATALOGS, {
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
    const created = await save(name);
    expect(created.status(), await created.text()).toBe(201);

    try {
      if (role === 'Editor') {
        const replacement = await save(survivor);
        expect(replacement.status(), await replacement.text()).toBe(201);
      }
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
      const agent = content.getByRole('combobox', { name: 'Coding agent' });
      await expect(content.getByRole('region', { name: 'Claude Code setup' })).toBeVisible();
      await expect(agent).toHaveValue('Claude Code');
      const catalogPicker = browser.getByRole('combobox', { name: 'Saved model catalog' });
      if ((await catalogPicker.inputValue()) !== name) {
        await catalogPicker.click();
        await catalogPicker.fill(name);
        await browser.getByRole('option', { name, exact: true }).click();
      }
      const model = browser.getByRole('combobox', { name: 'Model ID or alias' });

      if (role === 'Viewer') {
        await expect(browser.getByText('You can read catalogs but not discover their models')).toBeVisible();
        await expect(model).toHaveCount(0);
        await expect(content.getByText(/permission to read the config for/)).toContainText(name);
        await expect(content.getByText(/session insights/)).toHaveCount(0);
        await expect(content.getByRole('button', { name: /copy the url/i })).toHaveCount(0);
        expect(requests).toEqual([['GET', CATALOGS]]);
        expect((await browser.request.get(`${catalog}/config`)).status()).toBe(403);
        await attachCapture(pluginPage, testInfo, 'desktop-light');
      } else {
        await expect(model).toHaveValue('balanced (model ID)');
        await model.click();
        await expect(browser.getByRole('option', { name: 'balanced (model ID)' })).toBeVisible();
        await browser.getByRole('option', { name: 'team-balanced (alias for balanced)' }).click();
        await expect(model).toHaveValue('team-balanced (alias for balanced)');
        const setupResult = content.getByTestId('coding-agent-setup-result');
        await expect(setupResult).toBeVisible();
        await attachCapture(pluginPage, testInfo, 'desktop-dark');

        await agent.focus();
        await expect(agent).toBeFocused();
        await agent.press('ArrowDown');
        await expect(agent).toHaveAttribute('aria-expanded', 'true');
        const codex = browser.getByRole('option', { name: 'Codex', exact: true });
        await expect(codex).toBeVisible();
        await agent.press('End');
        const codexOptionID = await codex.getAttribute('id');
        expect(codexOptionID).toBeTruthy();
        await expect(agent).toHaveAttribute('aria-activedescendant', codexOptionID!);
        await agent.press('Enter');
        await expect(content.getByRole('region', { name: 'Codex setup' })).toBeVisible();
        await expect(content.getByText(/requires a Responses endpoint on saved catalogs/)).toBeVisible();
        await expect(content.getByRole('region', { name: 'Claude Code setup' })).toHaveCount(0);
        await expect(model).toHaveValue('team-balanced (alias for balanced)');
        await agent.click();
        await browser.getByRole('option', { name: 'Claude Code', exact: true }).click();
        await expect(model).toHaveValue('team-balanced (alias for balanced)');
        await expect(catalogPicker).toHaveValue(name);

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
        await expect(selected).toBeVisible();
        await expect(selected).toHaveCSS('white-space', 'normal');
        await expectHorizontalFit(content, 'page content', true);
        await expectHorizontalFit(agent, 'active agent picker');
        await expectHorizontalFit(catalogPicker, 'saved catalog picker');
        await expectHorizontalFit(model, 'model picker');
        await expectHorizontalFit(selected, 'selected model summary', true);
        const launch = content.getByTestId('claude-code-launch-command');
        await expectHorizontalFit(launch, 'Claude launch snippet');
        await expectHorizontalFit(
          content.getByRole('button', { name: 'Copy Claude Code launch' }),
          'Claude copy button'
        );
        expect(await launch.evaluate((element) => element.scrollWidth)).toBeGreaterThan(
          await launch.evaluate((element) => element.clientWidth)
        );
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
        await expect(catalogPicker).toHaveValue('');
        await catalogPicker.click();
        await catalogPicker.fill(name);
        await expect(browser.getByText('No options found.', { exact: true })).toBeVisible();
        await expect(browser.getByRole('option', { name, exact: true })).toHaveCount(0);
        await expect(model).toHaveCount(0);
        await expect(setupResult).toHaveCount(0);
        await expect(content.getByText(/session insights/)).toHaveCount(0);
        await expect(content.getByText(LONG_ALIAS, { exact: true })).toHaveCount(0);
        expect(requests).toEqual([
          ['GET', CATALOGS],
          ['GET', `${catalog}/config`],
          ['GET', CATALOGS],
        ]);
        await expect(browser.getByRole('button', { name: `Copy the URL of ${name}` })).toHaveCount(0);
        await expect(content.getByRole('region', { name: 'Claude Code setup' })).toBeVisible();
        await catalogPicker.fill(survivor);
        await browser.getByRole('option', { name: survivor, exact: true }).click();
        await expect(setupResult).toBeVisible();
        await expect(model).toHaveValue('balanced (model ID)');
        expect(requests).toEqual([
          ['GET', CATALOGS],
          ['GET', `${catalog}/config`],
          ['GET', CATALOGS],
          ['GET', `${CATALOGS}/${survivor}/config`],
        ]);
      }
      expect(await browser.content()).not.toContain(SENTINEL);
    } finally {
      if (role === 'Editor') {
        await page.request.delete(`${CATALOGS}/${survivor}`);
      }
      await page.request.delete(catalog);
    }
  });
}
