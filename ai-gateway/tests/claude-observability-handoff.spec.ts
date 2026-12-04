import { randomUUID } from 'node:crypto';
import { API_GROUP, API_VERSION, prefixRoute, ROUTES } from '../src/constants';
import { expect, test } from './fixtures';

const GATEWAY = `/apis/${API_GROUP}/${API_VERSION}`;
const CATALOGS = `${GATEWAY}/namespaces/default/modelcatalogs`;
const SIGIL_PLUGIN = 'grafana-agento11y-app';
const SIGIL_SETUP = `/a/${SIGIL_PLUGIN}/setup-coding-agent`;
const SETUP_RESPONSES = [
  { status: 200, body: 'Synthetic Agent Observability setup' },
  { status: 404, body: 'Agent Observability unavailable' },
];

test('opens optional Agent Observability setup without changing the direct Claude instructions', async ({
  page,
  pageAs,
}) => {
  const name = `e2e-claude-capture-${randomUUID()}`;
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
      secure: { claude: { create: 'e2e-catalog-sentinel-key-claude-capture' } },
    },
  });
  expect(created.status(), await created.text()).toBe(201);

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
    const catalogPicker = content.getByRole('combobox', { name: 'Saved model catalog' });
    await expect(catalogPicker).toBeVisible();
    if ((await catalogPicker.inputValue()) !== name) {
      await catalogPicker.click();
      await catalogPicker.fill(name);
      await browser.getByRole('option', { name, exact: true }).click();
    }
    const model = content.getByRole('combobox', { name: 'Model ID or alias' });
    await model.click();
    await browser.getByRole('option', { name: 'team-balanced (alias for balanced)' }).click();

    const claude = content.getByRole('region', { name: 'Claude Code setup' });
    const direct = claude.getByTestId('claude-code-launch-command');
    const handoff = claude.getByRole('region', { name: 'Agent Observability (optional)' });
    const setup = handoff.getByRole('link', { name: 'Open Agent Observability setup' });
    await expect(direct).toBeVisible();
    await expect(direct).toContainText('command claude --safe-mode');
    const directInstructions = await direct.innerText();
    await expect(handoff.getByText('Preview', { exact: true })).toBeVisible();
    await expect(setup).toHaveAttribute('href', SIGIL_SETUP);
    const withCapture = handoff.getByText('command claude --setting-sources user', { exact: false });
    await expect(withCapture).toBeHidden();
    await handoff.getByText('Already configured').click();
    await expect(handoff.getByText(/Hooks can run at startup and read the Grafana token/)).toBeVisible();
    await expect(withCapture).toBeVisible();
    await expect(withCapture).toContainText(`ANTHROPIC_BASE_URL='${new URL(catalog, browser.url()).href}'`);
    await expect(withCapture).toContainText("ANTHROPIC_MODEL='team-balanced'");
    await expect(withCapture).toContainText("ANTHROPIC_DEFAULT_HAIKU_MODEL='team-balanced'");
    await expect(withCapture).not.toContainText(/agento11y claude|--safe-mode|AGENTO11Y_/);
    await handoff.getByRole('button', { name: 'Copy Claude launch with existing capture' }).click();
    const readClipboard = () => browser.evaluate(() => navigator.clipboard.readText());
    await expect
      .poll(readClipboard)
      .toBe(directInstructions.replace('command claude --safe-mode', 'command claude --setting-sources user'));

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

    await handoff.getByRole('button', { name: 'Skip' }).press('Space');
    await expect(setup).toHaveCount(0);
    await expect(withCapture).toBeHidden();
    await expect(direct).toBeVisible();
    const show = handoff.getByRole('button', { name: 'Show Agent Observability setup' });
    await expect(show).toBeFocused();
    await show.press('Enter');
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
      expect(await direct.innerText()).toBe(directInstructions);
      await expect(model).toHaveValue('team-balanced (alias for balanced)');
    }
    await expect(handoff.getByText(/work without local capture tooling/)).toBeVisible();
    expect(setupRequests).toEqual([
      { method: 'GET', url: setupURL, referer: null },
      { method: 'GET', url: setupURL, referer: null },
    ]);
    expect(catalogRequests).toEqual([`GET ${CATALOGS}`, `GET ${catalog}/config`]);
  } finally {
    await page.request.delete(catalog);
  }
});
