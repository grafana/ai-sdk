import { generateKeyPairSync } from 'node:crypto';
import type { APIRequestContext, Request } from '@playwright/test';
import { accountsTest as test, BROWSER_ROLES, expect } from './fixtures';
import { API_GROUP, API_VERSION, catalogPageURL, ROUTES } from '../src/constants';

const CATALOGS = `/apis/${API_GROUP}/${API_VERSION}/namespaces/default/modelcatalogs`;
const DUMMY = 'e2e-catalog-sentinel-key-bedrock';
const REGION = 'us-east-2';
const FOUNDATION = 'amazon.nova-lite-v1:0';
const PROFILE = 'us.anthropic.claude-sonnet-4-6';
const PROFILE_ARN = `arn:aws:bedrock:${REGION}:123456789012:inference-profile/${PROFILE}`;

function bundle(mode: string) {
  return { accessKeyId: `${DUMMY}-${mode}-access`, secretAccessKey: `${DUMMY}-${mode}-secret` };
}

function call(request: APIRequestContext, name: string, model: string) {
  return request.post(`${CATALOGS}/${name}/language-model`, {
    headers: {
      'ai-language-model-id': model,
      'ai-language-model-specification-version': '4',
      'ai-language-model-streaming': 'false',
    },
    data: { prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }] },
  });
}

function writeTo(request: Request, method: string, name = '') {
  return request.method() === method && new URL(request.url()).pathname === `${CATALOGS}${name ? `/${name}` : ''}`;
}

function isCheck(request: Request) {
  return /\/(health|available-models)$/.test(new URL(request.url()).pathname);
}

test.use({ screenshot: 'off', video: 'off' });

test('Bedrock Admin creates, adds a manual model, rotates and blocks equivalent selectors', async ({
  page,
  gotoPage,
  accounts,
  pageAs,
}) => {
  const name = `e2e-bedrock-flow-${process.pid}-${Date.now()}`;
  const original = { ...bundle('delayed'), sessionToken: `${DUMMY}-delayed-token` };
  try {
    await gotoPage(`/${ROUTES.Catalogs}`);
    await page.getByRole('link', { name: 'New catalog' }).click();
    const checks: Request[] = [];
    page.on('request', (request) => {
      if (isCheck(request)) checks.push(request);
    });
    const consoleMessages: string[] = [];
    page.on('console', (message) => consoleMessages.push(message.text()));
    await page.getByLabel(/^Catalog name/).fill(name);
    await page.getByRole('radio', { name: 'Amazon Bedrock' }).click();
    await expect(page.getByLabel(/^Provider endpoint/)).toHaveCount(0);
    await page.getByLabel('AWS source region').fill(REGION);
    await page.getByLabel('AWS access key ID').fill(original.accessKeyId);
    await page.getByLabel('AWS secret access key').fill(original.secretAccessKey);
    await page.getByLabel('AWS session token (optional)').fill(original.sessionToken);
    const created = page.waitForResponse((response) => writeTo(response.request(), 'POST'));
    await page.getByRole('button', { name: 'Create catalog' }).click();
    expect((await created).status()).toBe(201);
    const card = page.getByRole('region', { name: 'bedrock', exact: true });
    await expect(card.getByText(`Source region: ${REGION}`)).toBeVisible();
    const serveEveryModel = card.getByRole('switch', { name: 'Serve every model' });
    await expect(serveEveryModel).not.toBeChecked();
    expect(checks).toHaveLength(0);

    const modelPicker = card.getByRole('combobox', { name: 'Add a model to bedrock' });
    await modelPicker.click();
    await expect(card.getByText('Loading provider models…')).toBeVisible();
    await expect(card.getByRole('option', { name: FOUNDATION, exact: true })).toBeVisible();
    await modelPicker.fill('manual-model');
    const kept = page.waitForResponse((response) => writeTo(response.request(), 'PUT', name));
    await card.getByRole('button', { name: 'Add model' }).click();
    const keptResponse = await kept;
    expect(keptResponse.status()).toBe(200);
    expect(keptResponse.request().postDataJSON().secure).toBeUndefined();
    await expect(card.getByRole('listitem', { name: 'manual-model', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Check health' }).click();
    await expect(card.getByText('Listing complete')).toBeVisible();
    await expect(card.getByText('Not listed in this inventory')).toBeVisible();
    await expect(page.getByText(/Listing results do not verify inference access/)).toBeVisible();

    await card.getByRole('button', { name: 'Rotate credential' }).click();
    const modal = page.getByRole('dialog');
    await expect(modal.getByLabel('AWS session token (optional)')).toHaveValue('');
    await modal.getByLabel('AWS access key ID').fill(bundle('partial').accessKeyId);
    await modal.getByLabel('AWS secret access key').fill(bundle('partial').secretAccessKey);
    const actionCount = checks.length;
    const rotation = page.waitForResponse((response) => writeTo(response.request(), 'PUT', name));
    await modal.getByRole('button', { name: 'Rotate credential' }).click();
    const rotated = await rotation;
    expect(rotated.status()).toBe(200);
    expect(rotated.request().postDataJSON().secure.bedrock.create === JSON.stringify(bundle('partial'))).toBe(true);
    await expect(modal).toHaveCount(0);
    expect(checks).toHaveLength(actionCount);
    await page.getByRole('button', { name: 'Check health' }).click();
    await expect(card.getByText('Listing incomplete')).toBeVisible();
    await expect(card.getByText('Not checked', { exact: true })).toBeVisible();
    await expect(page.getByText('No problems found')).toHaveCount(0);

    await serveEveryModel.press('Space');
    await expect(serveEveryModel).toBeChecked();
    expect((await call(accounts.Editor, name, `bedrock/${PROFILE_ARN}`)).status()).toBe(200);
    await card.getByLabel('Add a blocked model ID').fill(PROFILE);
    await card.getByRole('button', { name: 'Add blocked ID' }).click();
    await expect(card.getByRole('list', { name: 'Blocked model IDs' })).toContainText(PROFILE);
    expect((await call(accounts.Editor, name, `bedrock/${PROFILE_ARN}`)).status()).toBe(404);
    const manual = await call(accounts.Editor, name, 'manual-model');
    expect(manual.status()).toBe(200);
    expect((await manual.text()).includes('bedrock ok')).toBe(true);
    const stored = await accounts.Admin.get(`${CATALOGS}/${name}`);
    const savedText = await stored.text();
    expect(stored.status()).toBe(200);
    expect(savedText.includes(DUMMY)).toBe(false);
    expect((await page.content()).includes(DUMMY)).toBe(false);
    expect(consoleMessages.some((message) => message.includes(DUMMY))).toBe(false);
    for (const role of BROWSER_ROLES) {
      const reader = await pageAs(role);
      await reader.goto(catalogPageURL(name));
      await expect(reader.getByText(`Source region: ${REGION}`)).toBeVisible();
      await expect(reader.getByRole('button', { name: 'Rotate credential' })).toHaveCount(0);
      await expect(reader.getByRole('button', { name: 'Check health' })).toHaveCount(0);
      expect((await accounts[role].post(`${CATALOGS}/${name}/available-models?provider=bedrock`)).status()).toBe(403);
    }
  } finally {
    await accounts.Admin.delete(`${CATALOGS}/${name}`);
  }
});

test('mixed Vertex and Bedrock catalog keeps the publisher picker and distinct listing evidence', async ({
  accounts,
  page,
  gotoPage,
}) => {
  const name = `e2e-mixed-catalog-${process.pid}-${Date.now()}`;
  const vertexTarget = { provider: 'gcp', publisher: 'anthropic', model: 'claude-sonnet-4-6' };
  const foundationARN = `arn:aws:bedrock:${REGION}::foundation-model/${FOUNDATION}`;
  const key = generateKeyPairSync('rsa', { modulusLength: 2048 }).privateKey;
  const created = await accounts.Admin.post(CATALOGS, {
    data: {
      apiVersion: `${API_GROUP}/${API_VERSION}`,
      kind: 'ModelCatalog',
      metadata: { name },
      spec: {
        providers: {
          gcp: { type: 'vertex', project: 'e2e-saved-project', location: 'global', serveAllModels: true },
          aws: { type: 'bedrock', region: REGION },
        },
        models: { claude: { name: 'Claude', primary: vertexTarget } },
      },
      secure: {
        gcp: {
          create: JSON.stringify({
            clientEmail: 'e2e-saved-vertex-first@example.invalid',
            privateKey: key.export({ type: 'pkcs1', format: 'pem' }),
          }),
        },
        aws: { create: JSON.stringify(bundle('partial')) },
      },
    },
  });
  expect(created.status()).toBe(201);
  try {
    const checks: string[] = [];
    page.on('request', (request) => {
      if (isCheck(request)) checks.push(new URL(request.url()).searchParams.get('provider') ?? 'health');
    });
    await gotoPage(`/${ROUTES.EditCatalog}/${name}`);
    const gcp = page.getByRole('region', { name: 'gcp', exact: true });
    const aws = page.getByRole('region', { name: 'aws', exact: true });
    const block = gcp.getByRole('combobox', { name: 'Add a blocked model ID' });
    await expect(block).toHaveAccessibleDescription('Suggestions don’t verify project access.');
    await block.fill('claude-sonnet-4-6');
    await expect(block).toHaveAttribute('aria-expanded', 'false');
    expect(checks).toEqual([]);
    await block.click();
    await expect(gcp.getByRole('option', { name: 'claude-sonnet-4-6', exact: true })).toBeVisible();
    expect(checks).toEqual(['gcp']);
    await block.press('Escape');

    const add = aws.getByRole('combobox', { name: 'Add a model to aws' });
    await add.click();
    await expect(aws.getByText(/Bedrock listing is incomplete/)).toBeVisible();
    await expect(aws.getByRole('option', { name: foundationARN, exact: true })).toBeVisible();
    await add.fill(foundationARN);
    const write = page.waitForResponse((response) => writeTo(response.request(), 'PUT', name));
    await aws.getByRole('button', { name: 'Add model' }).click();
    const result = await write;
    expect(result.status()).toBe(200);
    const sent = result.request().postDataJSON();
    expect(sent.secure === undefined).toBe(true);
    expect(sent.spec.models.claude.primary).toEqual(vertexTarget);
    expect(sent.spec.models[foundationARN].primary).toEqual({ provider: 'aws', model: foundationARN });
    await expect(aws.getByRole('listitem', { name: foundationARN, exact: true })).toBeVisible();
    expect(checks).toEqual(['gcp', 'aws']);

    await page.getByRole('button', { name: 'Check health' }).click();
    await expect(gcp.getByText('Publisher listing read · Project access not checked')).toBeVisible();
    await expect(gcp.getByText('Model access not checked', { exact: true })).toBeVisible();
    await expect(aws.getByText('Listing incomplete')).toBeVisible();
    await expect(aws.getByText('Listed', { exact: true })).toBeVisible();
    await expect(page.getByText('No problems found')).toHaveCount(0);
    expect(checks).toEqual(['gcp', 'aws', 'health']);
  } finally {
    await accounts.Admin.delete(`${CATALOGS}/${name}`);
  }
});

test('Bedrock denied inventory does not gate a manual alias in pinned Grafana', async ({
  accounts,
  page,
  gotoPage,
}) => {
  const name = `e2e-bedrock-denied-${process.pid}-${Date.now()}`;
  const result = await accounts.Admin.post(CATALOGS, {
    data: {
      apiVersion: `${API_GROUP}/${API_VERSION}`,
      kind: 'ModelCatalog',
      metadata: { name },
      spec: {
        providers: { aws: { type: 'bedrock', region: REGION } },
        models: {
          balanced: { name: 'Balanced', aliases: ['assistant'], primary: { provider: 'aws', model: PROFILE_ARN } },
        },
      },
      secure: { aws: { create: JSON.stringify(bundle('denied')) } },
    },
  });
  expect(result.status()).toBe(201);
  try {
    await gotoPage(`/${ROUTES.EditCatalog}/${name}`);
    const card = page.getByRole('region', { name: 'aws', exact: true });
    await card.getByRole('combobox', { name: 'Add a model to aws' }).click();
    await expect(card.getByText(/Bedrock did not return a usable listing/)).toBeVisible();
    await page.getByRole('button', { name: 'Check health' }).click();
    await expect(card.getByText('Listing refused', { exact: true })).toBeVisible();
    await expect(card.getByText('Not checked', { exact: true })).toBeVisible();
    const config = await accounts.Editor.get(`${CATALOGS}/${name}/config`);
    expect(config.status()).toBe(200);
    expect((await config.json()).models[0].gateway.aliases).toEqual(['assistant']);
    expect((await call(accounts.Editor, name, 'assistant')).status()).toBe(200);
  } finally {
    await accounts.Admin.delete(`${CATALOGS}/${name}`);
  }
});
