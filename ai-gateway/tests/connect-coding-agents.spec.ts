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
                aliases: name === survivor ? ['replacement-balanced'] : ['team-balanced', LONG_ALIAS],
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
      const chooseHeading = content.getByRole('heading', { name: 'Choose agent and catalog' });
      const continueToSetup = content.getByRole('button', { name: 'Continue to setup' });
      await expect(chooseHeading).toBeVisible();
      await expect(content.getByText('1. Choose')).toHaveAttribute('aria-current', 'step');
      await expect(agent).toHaveValue('claude-code');
      const catalogPicker = browser.getByRole('combobox', { name: 'Saved model catalog' });
      if ((await catalogPicker.inputValue()) !== name) {
        await catalogPicker.click();
        await catalogPicker.fill(name);
        await browser.getByRole('option', { name, exact: true }).click();
      }
      const model = browser.getByRole('combobox', { name: 'Model ID or alias' });
      const override = content.getByRole('button', { name: 'Override model' });
      const launch = content.getByRole('heading', { name: 'Launch Claude Code' });
      const setupResult = content.getByTestId('coding-agent-setup-result');
      await expect(override).toHaveAttribute('aria-expanded', 'false');
      await expect(model).toHaveCount(0);
      expect(requests).toEqual([['GET', CATALOGS]]);

      if (role === 'Viewer') {
        await override.click();
        await expect(browser.getByText('Model override access needed')).toBeVisible();
        await expect(model).toHaveCount(0);
        await expect(content.getByText(/permission to read the config for/)).toContainText(name);
        await expect(content.getByRole('button', { name: /copy the url/i })).toHaveCount(0);
        expect((await browser.request.get(`${catalog}/config`)).status()).toBe(403);
        await continueToSetup.click();
        await expect(launch).toBeFocused();
        await expect(content.getByText('Agent defaults', { exact: true })).toBeVisible();
        expect(requests).toEqual([['GET', CATALOGS]]);
        await content.getByRole('button', { name: 'Check connection', exact: true }).click();
        await expect(content.getByRole('heading', { name: 'Check connection', exact: true })).toBeFocused();
        await expect(content.getByText('Reply with OK only. Do not use tools.', { exact: true })).toBeVisible();
        await expect(content.getByRole('region', { name: 'Agent Observability (optional)' })).toHaveCount(0);
        await content.getByRole('button', { name: 'Change', exact: true }).click();
        await expect(chooseHeading).toBeFocused();
        await expect(setupResult).toHaveCount(0);
        await expect(browser.getByText('Model override access needed')).toBeVisible();
        expect(requests).toEqual([['GET', CATALOGS]]);
        await attachCapture(pluginPage, testInfo, 'desktop-light');
      } else {
        await continueToSetup.click();
        const checkConnection = content.getByRole('button', { name: 'Check connection' });
        await expect(launch).toBeFocused();
        await expect(content.getByText('2. Launch')).toHaveAttribute('aria-current', 'step');
        await expect(chooseHeading).toHaveCount(0);
        await expect(catalogPicker).toBeHidden();
        await expect(setupResult).toBeVisible();
        await expect(content.getByText('Agent defaults', { exact: true })).toBeVisible();
        await expect(checkConnection).toBeEnabled();
        await expect(content.getByRole('button', { name: 'Copy Claude Code launch' })).toBeVisible();
        await attachCapture(pluginPage, testInfo, 'desktop-dark');
        await browser.setViewportSize({ width: 390, height: 900 });
        await checkConnection.click();
        await expect(content.getByRole('heading', { name: 'Check connection' })).toBeFocused();
        await expect(content.getByText('3. Check')).toHaveAttribute('aria-current', 'step');
        await expect(content.getByText('Reply with OK only. Do not use tools.', { exact: true })).toBeVisible();
        await expect(content.getByRole('button', { name: 'Copy Claude Code launch' })).toHaveCount(0);
        await expect(
          content.getByRole('button', { name: 'See tool calls and timing in Agent Observability' })
        ).toHaveAttribute('aria-expanded', 'false');
        await expect(content.getByRole('link', { name: 'Open Agent Observability setup' })).toHaveCount(0);
        await expectHorizontalFit(content, 'check page content', true);
        await attachCapture(pluginPage, testInfo, 'narrow');
        await browser.setViewportSize({ width: 1440, height: 1000 });
        expect(requests).toEqual([['GET', CATALOGS]]);
        await content.getByRole('button', { name: 'Change' }).click();
        await expect(chooseHeading).toBeFocused();
        await expect(catalogPicker).toHaveValue(name);

        await override.click();
        await expect(model).toHaveValue('');
        await model.click();
        await expect(browser.getByRole('option', { name: 'balanced (model ID)' })).toBeVisible();
        await browser.getByRole('option', { name: 'team-balanced (alias for balanced)' }).click();
        await expect(model).toHaveValue('team-balanced (alias for balanced)');

        await agent.focus();
        await expect(agent).toBeFocused();
        await agent.press('End');
        await expect(agent).toHaveValue('codex');
        await expect(chooseHeading).toBeVisible();
        await expect(content.getByText(/requires a Responses endpoint on saved catalogs/)).toBeVisible();
        await expect(continueToSetup).toBeDisabled();
        await expect(setupResult).toHaveCount(0);
        await expect(model).toHaveValue('team-balanced (alias for balanced)');
        await agent.press('Home');
        await expect(agent).toHaveValue('claude-code');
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
        await expectHorizontalFit(content, 'page content', true);
        await expectHorizontalFit(agent, 'active agent picker');
        await expectHorizontalFit(catalogPicker, 'saved catalog picker');
        await expectHorizontalFit(model, 'model picker');
        await continueToSetup.click();
        await expect(launch).toBeFocused();
        const selected = content.getByText(LONG_ALIAS, { exact: true });
        await expect(selected).toBeVisible();
        await expect(selected).toHaveCSS('white-space', 'normal');
        await expectHorizontalFit(selected, 'selected model summary', true);
        await expectHorizontalFit(content, 'launch page content', true);
        await content.getByRole('button', { name: 'Back' }).click();
        await expect(chooseHeading).toBeFocused();
        await expect(model).toHaveValue(`${LONG_ALIAS} (alias for balanced)`);
        await content.getByRole('button', { name: 'Use agent defaults' }).click();
        await expect(override).toBeFocused();
        await expect(model).toHaveValue('');
        await model.click();
        await model.fill(LONG_ALIAS_SUFFIX);
        await longOption.click();
        await expect(model).toHaveValue(`${LONG_ALIAS} (alias for balanced)`);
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
        await expect(continueToSetup).toBeDisabled();
        await expect(content.getByText(LONG_ALIAS, { exact: true })).toHaveCount(0);
        expect(requests).toEqual([
          ['GET', CATALOGS],
          ['GET', `${catalog}/config`],
          ['GET', CATALOGS],
        ]);
        await expect(browser.getByRole('button', { name: `Copy the URL of ${name}` })).toHaveCount(0);
        await expect(chooseHeading).toBeVisible();
        await catalogPicker.fill(survivor);
        await browser.getByRole('option', { name: survivor, exact: true }).click();
        await expect(continueToSetup).toBeEnabled();
        await expect(setupResult).toHaveCount(0);
        await expect(model).toHaveCount(0);
        expect(requests).toEqual([
          ['GET', CATALOGS],
          ['GET', `${catalog}/config`],
          ['GET', CATALOGS],
        ]);
        await override.click();
        await expect(model).toHaveValue('');
        await model.click();
        await expect(browser.getByRole('option', { name: 'replacement-balanced (alias for balanced)' })).toBeVisible();
        await expect(longOption).toHaveCount(0);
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
