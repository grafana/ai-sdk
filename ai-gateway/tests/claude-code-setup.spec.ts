import { randomUUID } from 'node:crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';
import { expect, test } from './fixtures';

const catalogs = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/modelcatalogs`;
const providerKeySentinel = 'synthetic-claude-preview-provider-key';
const launchCopy = { name: 'Copy Claude Code launch', exact: true };
const accessCopy = { name: 'Copy access request for your admin', exact: true };
const continueToSetup = { name: 'Continue to setup', exact: true };
const checkConnection = { name: 'Check connection', exact: true };
const checkPrompt = 'Reply with OK only. Do not use tools.';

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

async function chooseCatalog(browser: Page, wizard: Locator, name: string) {
  const picker = wizard.getByRole('combobox', { name: 'Saved model catalog' });
  await picker.click();
  await picker.fill(name);
  await browser.getByRole('option', { name, exact: true }).click();
  await expect(picker).toHaveValue(name);
}

async function readClipboard(browser: Page) {
  return browser.evaluate(() => navigator.clipboard.readText());
}

async function copyLaunch(browser: Page, wizard: Locator, catalogURL: string, model: string | null) {
  await expect(wizard.getByRole('heading', { name: 'Launch Claude Code' })).toBeVisible();
  await expect(wizard.getByText(checkPrompt, { exact: true })).toHaveCount(0);
  const command = wizard.getByTestId('claude-code-launch-command');
  await expect(command).toBeHidden();
  await wizard.getByRole('button', launchCopy).click();
  await wizard.getByText('Show command', { exact: true }).click();
  await expect(command).toBeVisible();
  const exact = await command.textContent();
  await expect.poll(() => readClipboard(browser)).toBe(exact);
  expect(exact).toContain(`ANTHROPIC_BASE_URL='${catalogURL}'`);
  if (model === null) {
    expect(exact).not.toMatch(/ANTHROPIC_(MODEL|DEFAULT_HAIKU_MODEL)/);
  } else {
    expect(exact).toContain(`ANTHROPIC_MODEL='${model}'`);
    expect(exact).toContain('ANTHROPIC_DEFAULT_HAIKU_MODEL="$ANTHROPIC_MODEL"');
  }
  expect(exact).toContain('ANTHROPIC_AUTH_TOKEN="${GRAFANA_SERVICE_ACCOUNT_TOKEN:?');
  expect(exact).toContain('command claude --safe-mode');
  expect(exact).not.toContain(providerKeySentinel);
}

async function expectNarrowLaunchFits(browser: Page, wizard: Locator) {
  await browser.setViewportSize({ width: 390, height: 900 });
  for (const target of [
    wizard,
    wizard.getByTestId('claude-code-launch-command'),
    wizard.getByRole('button', launchCopy),
  ]) {
    const bounds = await target.evaluate((element) => ({
      left: element.getBoundingClientRect().left,
      right: element.getBoundingClientRect().right,
      screenWidth: document.documentElement.clientWidth,
    }));
    expect(bounds.left).toBeGreaterThanOrEqual(0);
    expect(bounds.right).toBeLessThanOrEqual(bounds.screenWidth + 1);
  }
  expect(
    await wizard
      .getByTestId('claude-code-launch-command')
      .evaluate((element) => element.scrollWidth > element.clientWidth)
  ).toBe(true);
}

test('Claude Code wizard copies and shows one current launch, then guides a manual check without making inference requests', async ({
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
      const wizard = browser.getByTestId('connect-coding-agents');
      const models = wizard.getByRole('combobox', { name: 'Model ID or alias' });
      await expect(wizard.getByRole('heading', { name: 'Choose agent and catalog' })).toBeVisible();
      await expect(wizard.getByRole('combobox', { name: 'Coding agent' })).toHaveValue('claude-code');
      await chooseCatalog(browser, wizard, first);
      await expect(models).toHaveCount(0);
      await wizard.getByRole('button', continueToSetup).click();
      const firstURL = new URL(`${catalogs}/${first}`, browser.url()).href;
      await copyLaunch(browser, wizard, firstURL, null);
      expect(requests).toEqual([['GET', catalogs]]);
      await expectNarrowLaunchFits(browser, wizard);
      await browser.setViewportSize({ width: 1440, height: 1000 });
      await expect(wizard.getByRole('button', accessCopy)).toHaveCount(0);
      await wizard.getByText('Need a token?', { exact: true }).click();
      await wizard.getByRole('button', accessCopy).click();
      await expect.poll(() => readClipboard(browser)).toContain(`Catalog URL: ${firstURL}`);
      const adminRequest = await readClipboard(browser);
      expect(adminRequest).toContain('Grafana namespace: default');
      expect(adminRequest).toContain('modelcatalogs and modelcatalogs/messages (invoke Messages)');
      expect(adminRequest).toContain(
        'For an optional model override, I also need signed-in get access to modelcatalogs/config'
      );
      expect(adminRequest).not.toContain(providerKeySentinel);
      await wizard.getByRole('button', checkConnection).click();
      await expect(wizard.getByRole('heading', checkConnection)).toBeVisible();
      await expect(wizard.getByText(checkPrompt, { exact: true })).toBeVisible();
      await expect(wizard.getByText(/may incur charges/)).toBeVisible();
      await expect(wizard.getByRole('button', launchCopy)).toHaveCount(0);
      await expect(wizard.getByText('Connected', { exact: true })).toHaveCount(0);
      await wizard.getByText('Troubleshoot, revoke access, or undo').click();
      await expect(wizard.getByText('424 — Dependency failed')).toBeVisible();
      await expect(wizard.getByText(/open Override model, choose a catalog ID or alias/)).toBeVisible();
      await expect(wizard.getByText(firstURL, { exact: true })).toBeVisible();
      await expect(wizard.getByText(/matches your override/)).toHaveCount(0);
      await wizard.getByRole('button', { name: 'Back', exact: true }).click();
      await expect(wizard.getByRole('button', launchCopy)).toBeVisible();
      await wizard.getByRole('button', { name: 'Change', exact: true }).click();
      await wizard.getByRole('button', { name: 'Override model', exact: true }).click();
      const alias = `${firstModel.alias} (alias for ${firstModel.id})`;
      await models.click();
      await browser.getByRole('option', { name: alias, exact: true }).click();
      await expect(models).toHaveValue(alias);
      await wizard.getByRole('button', continueToSetup).click();
      await copyLaunch(browser, wizard, firstURL, firstModel.alias);
      await wizard.getByRole('button', { name: 'Change', exact: true }).click();
      await wizard.getByRole('button', { name: 'Use agent defaults', exact: true }).click();
      await wizard.getByRole('button', continueToSetup).click();
      await copyLaunch(browser, wizard, firstURL, null);
      await wizard.getByRole('button', { name: 'Change', exact: true }).click();
      await chooseCatalog(browser, wizard, second);
      await wizard.getByRole('button', continueToSetup).click();
      await copyLaunch(browser, wizard, new URL(`${catalogs}/${second}`, browser.url()).href, null);
      expect(await readClipboard(browser)).not.toContain(firstModel.alias);
      expect(requests).toEqual([
        ['GET', catalogs],
        ['GET', `${catalogs}/${first}/config`],
      ]);
    } finally {
      await page.request.delete(`${catalogs}/${second}`);
    }
  } finally {
    await page.request.delete(`${catalogs}/${first}`);
  }
});

test('Claude Code wizard keeps catalog-only setup usable with denied or empty optional model discovery', async ({
  page,
  pageAs,
}) => {
  const denied = await createCatalog(page.request, 'denied', { id: 'unavailable', alias: 'hidden' });
  try {
    const empty = await createCatalog(page.request, 'empty');
    try {
      const browser = await pageAs('Editor');
      await browser.route(`**${catalogs}/${denied}/config`, (route) => route.fulfill({ status: 403 }));
      await browser.goto(prefixRoute(ROUTES.ConnectCodingAgents));
      const wizard = browser.getByTestId('connect-coding-agents');
      const override = wizard.getByRole('button', { name: 'Override model', exact: true });
      const capture = wizard.getByRole('button', { name: 'See tool calls and timing in Agent Observability' });
      await chooseCatalog(browser, wizard, denied);
      await override.click();
      await expect(wizard.getByText('Model discovery access needed')).toBeVisible();
      await expect(wizard.getByRole('button', continueToSetup)).toBeEnabled();
      await wizard.getByRole('button', continueToSetup).click();
      await expect(wizard.getByRole('button', launchCopy)).toBeVisible();
      await wizard.getByRole('button', checkConnection).click();
      await expect(wizard.getByText(checkPrompt, { exact: true })).toBeVisible();
      await expect(capture).toHaveAttribute('aria-expanded', 'false');
      await wizard.getByRole('button', { name: 'Change', exact: true }).click();
      await chooseCatalog(browser, wizard, empty);
      await expect(override).toHaveAttribute('aria-expanded', 'false');
      await override.click();
      await expect(wizard.getByText('No model overrides are listed for this catalog')).toBeVisible();
      await expect(wizard.getByRole('combobox', { name: 'Model ID or alias' })).toHaveCount(0);
      await wizard.getByRole('button', continueToSetup).click();
      await expect(wizard.getByRole('button', launchCopy)).toBeVisible();
      await wizard.getByRole('button', checkConnection).click();
      await expect(wizard.getByText(checkPrompt, { exact: true })).toBeVisible();
      await expect(capture).toHaveAttribute('aria-expanded', 'false');
    } finally {
      await page.request.delete(`${catalogs}/${empty}`);
    }
  } finally {
    await page.request.delete(`${catalogs}/${denied}`);
  }
});
