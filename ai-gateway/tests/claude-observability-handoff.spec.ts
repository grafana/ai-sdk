import { randomUUID } from 'node:crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';
import { expect, test } from './fixtures';

const GATEWAY = `/apis/${API_GROUP}/${API_VERSION}`;
const CATALOGS = `${GATEWAY}/namespaces/default/modelcatalogs`;
const SIGIL_PLUGIN = 'grafana-agento11y-app';
const SIGIL_SETUP = `/a/${SIGIL_PLUGIN}/setup-coding-agent`;
const CAPTURE_LABEL = 'See tool calls and timing in Agent Observability';
const DIRECT_LAUNCH = 'command claude --safe-mode';
const CAPTURE_LAUNCH = 'command claude --setting-sources user';
const CHECK_PROMPT = 'Reply with OK only. Do not use tools.';
const PROVIDER_KEY_SENTINEL = 'e2e-catalog-sentinel-key-claude-capture';
const SETUP_RESPONSES = [
  { status: 200, body: 'Synthetic Agent Observability setup' },
  { status: 404, body: 'Agent Observability unavailable' },
];

async function createCatalog(request: APIRequestContext) {
  const name = `e2e-claude-capture-${randomUUID()}`;
  const created = await request.post(CATALOGS, {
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
      secure: { claude: { create: PROVIDER_KEY_SENTINEL } },
    },
  });
  expect(created.status(), await created.text()).toBe(201);
  return name;
}

async function chooseCatalog(browser: Page, name: string) {
  const catalogPicker = browser.getByRole('combobox', { name: 'Saved model catalog' });
  await expect(catalogPicker).toBeVisible();
  if ((await catalogPicker.inputValue()) !== name) {
    await catalogPicker.click();
    await catalogPicker.fill(name);
    await browser.getByRole('option', { name, exact: true }).click();
  }
  await expect(catalogPicker).toHaveValue(name);
}

function readClipboard(browser: Page) {
  return browser.evaluate(() => navigator.clipboard.readText());
}

async function copyDirectLaunch(browser: Page) {
  const wizard = browser.getByTestId('connect-coding-agents');
  await wizard.getByText('Show command', { exact: true }).click();
  const command = wizard.getByTestId('claude-code-launch-command');
  await expect(command).toBeVisible();
  const expected = await command.textContent();
  expect(expected).toContain(DIRECT_LAUNCH);
  await wizard.getByRole('button', { name: 'Copy Claude Code launch' }).click();
  await expect.poll(() => readClipboard(browser)).toBe(expected);
  return readClipboard(browser);
}

test('keeps catalog-only Claude setup usable when optional Agent Observability is skipped or unavailable', async ({
  page,
  pageAs,
}, testInfo) => {
  const name = await createCatalog(page.request);
  const catalog = `${CATALOGS}/${name}`;
  try {
    const browser = await pageAs('Editor');
    const context = browser.context();
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    const catalogRequests: string[] = [];
    const setupRequests: Array<{ method: string; url: string; referer: string | null }> = [];
    browser.on('request', (request) => {
      const path = new URL(request.url()).pathname;
      if (path.startsWith(GATEWAY)) {
        catalogRequests.push(`${request.method()} ${path}`);
      }
    });
    await context.route(
      (url) => url.pathname.split('/').includes(SIGIL_PLUGIN),
      async (route) => {
        const request = route.request();
        const response = SETUP_RESPONSES[setupRequests.length];
        setupRequests.push({
          method: request.method(),
          url: request.url(),
          referer: await request.headerValue('referer'),
        });
        if (!response || new URL(request.url()).pathname !== SIGIL_SETUP) {
          await route.abort();
          return;
        }
        await route.fulfill({ ...response, contentType: 'text/plain' });
      }
    );

    await browser.goto(prefixRoute(ROUTES.ConnectCodingAgents));
    const content = browser.getByTestId('connect-coding-agents');
    const chooser = content.getByRole('heading', { name: 'Choose agent and catalog', exact: true });
    const launch = content.getByRole('heading', { name: 'Launch Claude Code', exact: true });
    const check = content.getByRole('heading', { name: 'Check connection', exact: true });
    const continueToSetup = content.getByRole('button', { name: 'Continue to setup', exact: true });
    const checkConnection = content.getByRole('button', { name: 'Check connection', exact: true });
    const copyDirect = content.getByRole('button', { name: 'Copy Claude Code launch' });
    const handoff = content.getByRole('region', { name: 'Agent Observability (optional)' });
    const disclosure = handoff.getByRole('button', { name: CAPTURE_LABEL });
    const setup = handoff.getByRole('link', { name: 'Open Agent Observability setup' });
    const withCapture = handoff.locator('pre');

    await expect(chooser).toBeVisible();
    await expect(handoff).toHaveCount(0);
    await chooseCatalog(browser, name);
    await expect(content.getByRole('button', { name: 'Override model' })).toHaveAttribute('aria-expanded', 'false');
    await expect(content.getByRole('combobox', { name: 'Model ID or alias' })).toBeHidden();

    await continueToSetup.click();
    await expect(launch).toBeVisible();
    await expect(chooser).toHaveCount(0);
    await expect(handoff).toHaveCount(0);
    const directInstructions = await copyDirectLaunch(browser);
    const expectedURL = new URL(catalog, browser.url()).href;
    expect(directInstructions).toContain(`ANTHROPIC_BASE_URL='${expectedURL}'`);
    expect(directInstructions).not.toMatch(/\b(?:ANTHROPIC_MODEL|ANTHROPIC_DEFAULT_HAIKU_MODEL)\b/);
    expect(directInstructions).not.toContain(PROVIDER_KEY_SENTINEL);

    await checkConnection.click();
    await expect(check).toBeVisible();
    await expect(launch).toHaveCount(0);
    await expect(copyDirect).toHaveCount(0);
    await expect(content.getByText(CHECK_PROMPT, { exact: true })).toBeVisible();
    await expect(handoff.getByText('Preview', { exact: true })).toBeVisible();
    await expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    await expect(setup).toHaveCount(0);
    await expect(handoff.getByText('Already configured')).toHaveCount(0);
    await expect(withCapture).toHaveCount(0);

    await disclosure.press('Enter');
    await expect(setup).toHaveAttribute('href', SIGIL_SETUP);
    await expect(withCapture).toBeHidden();
    await handoff.getByText('Already configured').press('Enter');
    await expect(handoff.getByText(/Hooks can run at startup and read the Grafana token/)).toBeVisible();
    await expect(withCapture).toBeVisible();
    await browser.keyboard.press('Tab');
    await expect(withCapture).toBeFocused();
    await expect(withCapture).toContainText(`ANTHROPIC_BASE_URL='${expectedURL}'`);
    await expect(withCapture).not.toContainText(
      /agento11y claude|--safe-mode|AGENTO11Y_|ANTHROPIC_(?:MODEL|DEFAULT_HAIKU_MODEL)/
    );
    const copyCapture = handoff.getByRole('button', { name: 'Copy Claude launch with existing capture' });
    await copyCapture.click();
    const expectedCapture = directInstructions.replace(DIRECT_LAUNCH, CAPTURE_LAUNCH);
    expect(await withCapture.textContent()).toBe(expectedCapture);
    await expect.poll(() => readClipboard(browser)).toBe(expectedCapture);

    await browser.setViewportSize({ width: 390, height: 900 });
    await expect(withCapture).toBeVisible();
    await expect
      .poll(
        () =>
          handoff.evaluate((element) => {
            const { left, right } = element.getBoundingClientRect();
            return Math.max(
              -left,
              right - document.documentElement.clientWidth,
              element.scrollWidth - element.clientWidth
            );
          }),
        { message: 'the expanded handoff fits the narrow page without horizontal overflow' }
      )
      .toBeLessThanOrEqual(1);

    await expect(content).not.toContainText(PROVIDER_KEY_SENTINEL);
    await testInfo.attach('expanded-capture-preview', {
      body: await handoff.screenshot({ animations: 'disabled' }),
      contentType: 'image/png',
    });
    await handoff.getByRole('button', { name: 'Skip' }).press('Space');
    await expect(setup).toHaveCount(0);
    await expect(withCapture).toHaveCount(0);
    await expect(check).toBeVisible();
    await expect(disclosure).toBeFocused();
    await disclosure.press('Enter');
    await expect(setup).toBeVisible();
    await browser.keyboard.press('Tab');
    await expect(setup).toBeFocused();
    expect(setupRequests).toHaveLength(0);

    const gatewayPage = browser.url();
    const setupURL = new URL(SIGIL_SETUP, gatewayPage).href;
    for (const expected of SETUP_RESPONSES) {
      const [popup, response] = await Promise.all([
        context.waitForEvent('page'),
        context.waitForEvent('response', (candidate) => candidate.url() === setupURL),
        setup.click(),
      ]);
      expect(response.status()).toBe(expected.status);
      await expect(popup).toHaveURL(setupURL);
      await expect(popup.locator('body')).toHaveText(expected.body);
      await popup.close();
      await expect(browser).toHaveURL(gatewayPage);
      await expect(check).toBeVisible();
      await expect(content.getByText(CHECK_PROMPT, { exact: true })).toBeVisible();
    }
    await expect(handoff.getByText(/check the Gateway connection without Agent Observability/)).toBeVisible();
    await handoff.getByRole('button', { name: 'Skip' }).click();
    await content.getByRole('button', { name: 'Back', exact: true }).click();
    await expect(launch).toBeVisible();
    await expect(handoff).toHaveCount(0);
    expect(await copyDirectLaunch(browser)).toBe(directInstructions);

    await content.getByRole('button', { name: 'Change', exact: true }).click();
    await expect(chooser).toBeVisible();
    await expect(content.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue(name);
    await expect(content.getByRole('combobox', { name: 'Model ID or alias' })).toBeHidden();
    await continueToSetup.click();
    await checkConnection.click();
    await expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    expect(setupRequests).toEqual([
      { method: 'GET', url: setupURL, referer: null },
      { method: 'GET', url: setupURL, referer: null },
    ]);
    expect(catalogRequests).toEqual([`GET ${CATALOGS}`]);
  } finally {
    await page.request.delete(catalog);
  }
});

test('copies the same optional model override in the direct and existing capture launches', async ({
  page,
  pageAs,
}) => {
  const name = await createCatalog(page.request);
  try {
    const browser = await pageAs('Editor');
    await browser.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await browser.goto(prefixRoute(ROUTES.ConnectCodingAgents));
    await chooseCatalog(browser, name);
    const content = browser.getByTestId('connect-coding-agents');
    await content.getByRole('button', { name: 'Override model', exact: true }).click();
    await content.getByRole('combobox', { name: 'Model ID or alias' }).click();
    await browser.getByRole('option', { name: 'team-balanced (alias for balanced)', exact: true }).click();
    await content.getByRole('button', { name: 'Continue to setup', exact: true }).click();
    const direct = await copyDirectLaunch(browser);
    expect(direct).toContain(`ANTHROPIC_BASE_URL='${new URL(`${CATALOGS}/${name}`, browser.url()).href}'`);
    expect(direct).toContain("ANTHROPIC_MODEL='team-balanced'");
    expect(direct).toContain('ANTHROPIC_DEFAULT_HAIKU_MODEL="$ANTHROPIC_MODEL"');
    await content.getByRole('button', { name: 'Check connection', exact: true }).click();
    await content.getByRole('button', { name: CAPTURE_LABEL }).click();
    const handoff = content.getByRole('region', { name: 'Agent Observability (optional)' });
    await handoff.getByText('Already configured').click();
    const expectedCapture = direct.replace(DIRECT_LAUNCH, CAPTURE_LAUNCH);
    expect(await handoff.locator('pre').textContent()).toBe(expectedCapture);
    await handoff.getByRole('button', { name: 'Copy Claude launch with existing capture' }).click();
    await expect.poll(() => readClipboard(browser)).toBe(expectedCapture);
  } finally {
    await page.request.delete(`${CATALOGS}/${name}`);
  }
});
