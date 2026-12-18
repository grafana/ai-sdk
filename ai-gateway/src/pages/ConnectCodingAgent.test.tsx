import React from 'react';
import { OrgRole } from '@grafana/data';
import { config, getBackendSrv, getPluginSettings, PluginPageProps } from '@grafana/runtime';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import ConnectCodingAgent from './ConnectCodingAgent';
import { CatalogActions } from '../permissions';
import { signInAs } from '../testUtils';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appUrl: 'https://grafana.example/grafana/', appSubUrl: '/grafana', namespace: 'stacks-123' },
  getBackendSrv: jest.fn(),
  getPluginSettings: jest.fn(),
  PluginPage: ({ renderTitle, subTitle, actions, children }: PluginPageProps) => (
    <>
      {renderTitle?.('Connect coding agent')}
      {subTitle}
      {actions}
      {children}
    </>
  ),
}));

const NAMESPACE = '/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123';
const KEY_URL = `${NAMESPACE}/coding-agent-keys`;
const CATALOGS_URL = `${NAMESPACE}/modelcatalogs`;
const TEAM_URL = `https://grafana.example${CATALOGS_URL}/team`;
const modelsURL = (catalog: string) => `${CATALOGS_URL}/${catalog}/v1/models`;
const KEY = { createdAt: '2026-10-01T12:04:00Z', lastUsedAt: '2026-10-02T12:40:00Z' };
const ISSUED_TOKEN = 'example-new-token';
const UNSUPPORTED = { status: 501, data: { code: 'unsupported' } };
const NO_ACCESS = 'Ask a Grafana administrator for the Editor role or, where available, the Model invoker role.';
const REPLACE_WARNING = /stops the old one from working immediately.+without a key; try again/;
const UNUSABLE_ACCOUNT_MESSAGE = 'Ask a Grafana administrator to check the coding-agent-<uid> service account.';

const view = jest.fn();
const list = jest.fn();
const listModels = jest.fn();
const backend = { get: jest.fn(), post: jest.fn(), delete: jest.fn() };
const clipboard = jest.fn();
const appSettings = jest.mocked(getPluginSettings);

function setAgentObservabilityEnabled(enabled: boolean) {
  appSettings.mockResolvedValue({ enabled } as Awaited<ReturnType<typeof getPluginSettings>>);
}

beforeEach(() => {
  [view, list, listModels, clipboard, appSettings, ...Object.values(backend)].forEach((mock) => mock.mockReset());
  config.namespace = 'stacks-123';
  setAgentObservabilityEnabled(false);
  signInAs(OrgRole.Editor, [CatalogActions.Read, CatalogActions.Invoke]);
  view.mockResolvedValue({ key: null });
  list.mockResolvedValue({
    items: [
      {
        metadata: { name: 'team' },
        spec: {
          models: {
            'team-sonnet': { name: 'Team Sonnet', primary: { provider: 'anthropic', model: 'claude-sonnet-5' } },
            'team-haiku': { name: 'Team Haiku', primary: { provider: 'anthropic', model: 'claude-haiku-4-5' } },
          },
        },
      },
      {
        metadata: { name: 'sandbox' },
        spec: {
          models: {
            'sandbox/review': { name: 'Sandbox "Review" {env:LABEL} {file:label}', aliases: ['sandbox/review-latest'] },
          },
          allowClientObservabilityOptOut: false,
        },
      },
      {
        metadata: { name: 'opt-out' },
        spec: { models: { 'team-sonnet': { name: 'Team Sonnet' } }, allowClientObservabilityOptOut: true },
      },
    ],
  });
  listModels.mockImplementation(async (url) => {
    switch (url) {
      case modelsURL('team'):
        return modelPage([
          { id: 'team-sonnet', display_name: 'Team Sonnet' },
          { id: 'team-haiku', display_name: 'Team Haiku' },
        ]);
      case modelsURL('sandbox'):
        return modelPage([
          { id: 'sandbox/review', display_name: 'Sandbox "Review" {env:LABEL} {file:label}' },
          { id: 'sandbox/review-latest', display_name: 'sandbox/review-latest' },
        ]);
      case modelsURL('opt-out'):
        return modelPage([{ id: 'team-sonnet', display_name: 'Team Sonnet' }]);
      default:
        throw new Error(`Unexpected model listing ${url}`);
    }
  });
  backend.get.mockImplementation((url, params) => {
    switch (url) {
      case KEY_URL:
        return view();
      case CATALOGS_URL:
        return list();
      default:
        if (url.endsWith('/v1/models')) {
          return listModels(url, params);
        }
        throw new Error(`Unexpected GET ${url}`);
    }
  });
  jest.mocked(getBackendSrv).mockReturnValue(backend as unknown as ReturnType<typeof getBackendSrv>);
  Object.defineProperty(document, 'execCommand', {
    configurable: true,
    value: (command: string) => {
      if (command === 'copy' && document.activeElement instanceof HTMLTextAreaElement) {
        clipboard(document.activeElement.value);
      }
    },
  });
});

afterEach(() => {
  Reflect.deleteProperty(document, 'execCommand');
});

function modelPage(data: Array<{ id: string; display_name: string }>, hasMore = false) {
  return { data, has_more: hasMore, last_id: data.at(-1)?.id ?? null };
}

async function selectCatalog(name = 'team') {
  const combobox = await screen.findByRole('combobox', { name: 'Catalog' });
  fireEvent.click(combobox);
  fireEvent.change(combobox, { target: { value: name } });
  fireEvent.keyDown(combobox, { key: 'ArrowDown' });
  fireEvent.keyDown(combobox, { key: 'Enter' });
}

async function copy(name: string, expected: string) {
  clipboard.mockClear();
  fireEvent.click(screen.getByRole('button', { name: `Copy ${name}` }));
  await waitFor(() => expect(clipboard).toHaveBeenLastCalledWith(expected));
}

function codexTOML(model: string, catalogURL = TEAM_URL) {
  return `model = "${model}"
model_provider = "grafana-ai-gateway"

[model_providers.grafana-ai-gateway]
name = "Grafana AI Gateway"
base_url = "${catalogURL}/v1"
env_key = "GRAFANA_AI_GATEWAY_TOKEN"
wire_api = "responses"`;
}

function yourKey() {
  return screen.getByRole('region', { name: 'Your key' });
}

async function createKey() {
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  await screen.findByRole('button', { name: 'Copy key' });
}

function expectCLIInstructions(command: string) {
  const setup = screen.getByRole('link', { name: 'Agent Observability setup' });
  expect(setup).toHaveAttribute('href', '/grafana/a/grafana-agento11y-app/setup-coding-agent');
  expect(setup).toHaveAttribute('target', '_blank');
  expect(screen.getByRole('link', { name: 'install the agento11y CLI' })).toHaveAttribute(
    'href',
    expect.stringMatching(/agento11y.*#install$/)
  );
  expect(screen.getByText('agento11y login')).toBeInTheDocument();
  expect(setup.closest('p')).toHaveTextContent(
    /run agento11y login and choose Grafana Cloud.+paste its connection block/
  );
  expect(screen.getByText(command)).toBeInTheDocument();
  expect(screen.queryByText('Avoid recording usage twice')).not.toBeInTheDocument();
}

describe('usage tracking', () => {
  beforeEach(() => {
    setAgentObservabilityEnabled(true);
    view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: KEY });
    backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  });

  test('copies the exact Claude Code shell and settings for both modes with the same key', async () => {
    render(<ConnectCodingAgent />);
    expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
    await selectCatalog();
    await createKey();

    expect(appSettings).toHaveBeenCalledWith('grafana-agento11y-app');
    expect(screen.getByRole('radio', { name: 'Gateway records' })).toBeChecked();
    expect(screen.getByText(/No installation is needed/)).toBeInTheDocument();
    expect(screen.getByText(/disable it before starting the agent/)).toBeInTheDocument();
    expect(screen.queryByText('agento11y login')).not.toBeInTheDocument();

    for (const mode of ['gateway', 'cli']) {
      if (mode === 'cli') {
        fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
        expectCLIInstructions('agento11y claude');
      }
      fireEvent.click(screen.getByRole('tab', { name: 'Environment variables' }));
      await copy(
        'environment variables',
        `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='${ISSUED_TOKEN}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'\nexport ANTHROPIC_CUSTOM_HEADERS='X-Grafana-Coding-Agent-Capture: ${mode}'`
      );
      fireEvent.click(screen.getByRole('tab', { name: 'Settings file' }));
      await copy(
        'settings',
        JSON.stringify(
          {
            env: {
              ANTHROPIC_BASE_URL: TEAM_URL,
              ANTHROPIC_AUTH_TOKEN: ISSUED_TOKEN,
              ANTHROPIC_API_KEY: '',
              CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: '1',
              ANTHROPIC_CUSTOM_HEADERS: `X-Grafana-Coding-Agent-Capture: ${mode}`,
            },
          },
          null,
          2
        )
      );
    }
    await copy('key', ISSUED_TOKEN);
    expect(backend.post).toHaveBeenCalledTimes(1);
    expect(backend.delete).not.toHaveBeenCalled();
    expect(listModels).not.toHaveBeenCalled();
  });

  test('copies the exact OpenCode provider and keeps its token export in both modes', async () => {
    render(<ConnectCodingAgent />);
    fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
    await selectCatalog();
    await createKey();

    for (const mode of ['gateway', 'cli']) {
      if (mode === 'cli') {
        fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
        expectCLIInstructions('agento11y opencode');
      }
      await copy('OpenCode token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);
      await copy(
        'OpenCode configuration',
        JSON.stringify(
          {
            $schema: 'https://opencode.ai/config.json',
            providers: {
              'grafana-ai-gateway': {
                name: 'Grafana AI Gateway',
                package: '@opencode/ai/providers/openai-compatible',
                settings: {
                  baseURL: `${TEAM_URL}/v1`,
                  apiKey: '{env:GRAFANA_AI_GATEWAY_TOKEN}',
                  headers: { 'X-Grafana-Coding-Agent-Capture': mode },
                },
                models: { 'team-sonnet': { name: 'Team Sonnet' }, 'team-haiku': { name: 'Team Haiku' } },
              },
            },
          },
          null,
          2
        )
      );
    }
  });

  test('copies the selected served model in the exact Codex TOML for both recording modes', async () => {
    listModels
      .mockResolvedValueOnce(modelPage([{ id: 'anthropic/claude-sonnet-5', display_name: 'Sonnet' }], true))
      .mockResolvedValueOnce(modelPage([{ id: 'anthropic/claude-haiku-4-5', display_name: 'Haiku' }]));
    render(<ConnectCodingAgent />);
    fireEvent.click(screen.getByRole('radio', { name: 'Codex' }));
    await selectCatalog();
    await createKey();

    const headers = '\n\n[model_providers.grafana-ai-gateway.http_headers]';
    const gateway = `${headers}\n"X-Grafana-Coding-Agent-Capture" = "gateway"\n"X-Grafana-Coding-Agent" = "codex"`;
    const cli = `${headers}\n"X-Grafana-Coding-Agent-Capture" = "cli"`;
    const model = await screen.findByRole('combobox', { name: 'Default model' });
    expect(screen.getByRole('radio', { name: 'Gateway records' })).toBeChecked();
    expect(screen.getByText('codex', { exact: true })).toBeInTheDocument();
    await copy('Codex configuration', codexTOML('anthropic/claude-sonnet-5') + gateway);

    fireEvent.click(model);
    fireEvent.change(model, { target: { value: 'Haiku' } });
    fireEvent.keyDown(model, { key: 'ArrowDown' });
    fireEvent.keyDown(model, { key: 'Enter' });
    await copy('Codex configuration', codexTOML('anthropic/claude-haiku-4-5') + gateway);

    fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
    expectCLIInstructions('agento11y codex');
    expect(screen.getByText('/hooks', { exact: true })).toBeInTheDocument();
    await copy('Codex configuration', codexTOML('anthropic/claude-haiku-4-5') + cli);
    await copy('Codex token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);

    await selectCatalog('sandbox');
    await screen.findByRole('button', { name: 'Copy Codex configuration' });
    expect(screen.queryByRole('radio', { name: 'agento11y CLI' })).not.toBeInTheDocument();
    expect(screen.queryByText('/hooks', { exact: true })).not.toBeInTheDocument();
    await copy(
      'Codex configuration',
      codexTOML('sandbox/review', `https://grafana.example${CATALOGS_URL}/sandbox`) + gateway
    );
    await copy('Codex token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);

    expect(listModels.mock.calls).toEqual([
      [modelsURL('team'), { limit: 1000 }],
      [modelsURL('team'), { limit: 1000, after_id: 'anthropic/claude-sonnet-5' }],
      [modelsURL('sandbox'), { limit: 1000 }],
    ]);
    expect(backend.post).toHaveBeenCalledTimes(1);
    expect(backend.delete).not.toHaveBeenCalled();
  });

  test('copies the exact Pi provider, with session affinity only for Gateway recording', async () => {
    render(<ConnectCodingAgent />);
    fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
    await selectCatalog();
    await createKey();

    expect(screen.getByRole('radio', { name: 'Gateway records' })).toBeChecked();
    for (const mode of ['gateway', 'cli', 'gateway']) {
      if (mode === 'cli') {
        fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
        expectCLIInstructions('agento11y pi');
      } else {
        fireEvent.click(screen.getByRole('radio', { name: 'Gateway records' }));
        expect(screen.getByText('pi', { exact: true })).toBeInTheDocument();
        expect(screen.getByText('Avoid recording usage twice')).toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Agent Observability setup' })).not.toBeInTheDocument();
      }
      await copy('Pi token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);
      await copy(
        'Pi configuration',
        JSON.stringify(
          {
            providers: {
              'grafana-ai-gateway': {
                baseUrl: `${TEAM_URL}/v1`,
                api: 'openai-completions',
                apiKey: '$GRAFANA_AI_GATEWAY_TOKEN',
                headers:
                  mode === 'gateway'
                    ? { 'X-Grafana-Coding-Agent-Capture': 'gateway', 'X-Grafana-Coding-Agent': 'pi' }
                    : { 'X-Grafana-Coding-Agent-Capture': 'cli' },
                ...(mode === 'gateway' && {
                  compat: { sendSessionAffinityHeaders: true, sessionAffinityFormat: 'openai-nosession' },
                }),
                models: [
                  { id: 'team-sonnet', name: 'Team Sonnet' },
                  { id: 'team-haiku', name: 'Team Haiku' },
                ],
              },
            },
          },
          null,
          2
        )
      );
    }
    expect(backend.post).toHaveBeenCalledTimes(1);
    expect(backend.delete).not.toHaveBeenCalled();
  });

  test('resets on agent or catalog change and does not offer CLI for explicit false', async () => {
    render(<ConnectCodingAgent />);
    await selectCatalog();
    await createKey();
    fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));

    fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
    expect(await screen.findByRole('radio', { name: 'Gateway records' })).toBeChecked();
    fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
    await selectCatalog('opt-out');
    expect(await screen.findByRole('radio', { name: 'Gateway records' })).toBeChecked();
    fireEvent.click(screen.getByRole('radio', { name: 'agento11y CLI' }));
    await selectCatalog('sandbox');
    expect(await screen.findByText('This catalog requires Gateway recording.')).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: 'agento11y CLI' })).not.toBeInTheDocument();
    expect(screen.queryByText('agento11y login')).not.toBeInTheDocument();
    expect(screen.getByText('Avoid recording usage twice')).toBeInTheDocument();
    expect(screen.getByText('opencode')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Copy OpenCode configuration' }));
    await waitFor(() => expect(clipboard.mock.lastCall?.[0]).toContain('"X-Grafana-Coding-Agent-Capture": "gateway"'));
    await selectCatalog();
    expect(await screen.findByRole('radio', { name: 'Gateway records' })).toBeChecked();
    await copy('key', ISSUED_TOKEN);
    expect(backend.post).toHaveBeenCalledTimes(1);
  });

  test.each(['default', 'org-1', 'stacks-0'])('does not check app settings for namespace %s', async (namespace) => {
    config.namespace = namespace;
    backend.get.mockImplementation((url) => (url.endsWith('/modelcatalogs') ? list() : view()));
    render(<ConnectCodingAgent />);
    await selectCatalog();
    await createKey();
    expect(appSettings).not.toHaveBeenCalled();
    expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
    await copy(
      'environment variables',
      `export ANTHROPIC_BASE_URL='${TEAM_URL.replace('stacks-123', namespace)}'\nexport ANTHROPIC_AUTH_TOKEN='${ISSUED_TOKEN}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
    );
  });

  test.each(['disabled', 'unavailable'])('uses unmarked configuration when the app is %s', async (state) => {
    if (state === 'disabled') {
      setAgentObservabilityEnabled(false);
    } else {
      appSettings.mockRejectedValue(new Error('App settings unavailable'));
    }
    render(<ConnectCodingAgent />);
    await selectCatalog();
    await createKey();
    expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
    await copy(
      'environment variables',
      `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='${ISSUED_TOKEN}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
    );
  });

  test('waits for initial availability before showing a copyable Cloud recipe', async () => {
    let resolveSettings!: (settings: Awaited<ReturnType<typeof getPluginSettings>>) => void;
    appSettings.mockReturnValue(new Promise((resolve) => (resolveSettings = resolve)));
    render(<ConnectCodingAgent />);
    await selectCatalog();
    await createKey();
    expect(screen.getByText('Checking usage tracking…')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Copy environment variables' })).not.toBeInTheDocument();
    await act(async () => resolveSettings({ enabled: true } as Awaited<ReturnType<typeof getPluginSettings>>));
    expect(screen.getByRole('radio', { name: 'Gateway records' })).toBeChecked();
    expect(screen.getByRole('button', { name: 'Copy environment variables' })).toBeEnabled();
  });

  test('uses inference-only setup after a timeout and ignores a late response', async () => {
    jest.useFakeTimers();
    try {
      let resolveSettings!: (settings: Awaited<ReturnType<typeof getPluginSettings>>) => void;
      appSettings.mockReturnValue(new Promise((resolve) => (resolveSettings = resolve)));
      render(<ConnectCodingAgent />);
      await selectCatalog();
      await createKey();

      act(() => jest.advanceTimersByTime(5000));
      expect(screen.queryByText('Checking usage tracking…')).not.toBeInTheDocument();
      const expected = `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='${ISSUED_TOKEN}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`;
      await copy('environment variables', expected);
      await act(async () => resolveSettings({ enabled: true } as Awaited<ReturnType<typeof getPluginSettings>>));
      expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
      await copy('environment variables', expected);
    } finally {
      jest.useRealTimers();
    }
  });
});

test('creates a key and copies the exact Claude Code configuration for the selected catalog', async () => {
  view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: { ...KEY, lastUsedAt: null } });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  const page = render(<ConnectCodingAgent />);

  expect(screen.getByRole('heading', { name: 'Connect coding agent' })).toBeInTheDocument();
  expect(screen.getByText('Preview')).toBeInTheDocument();
  expect(screen.getByRole('radio', { name: 'Claude Code' })).toBeChecked();
  expect(screen.getByRole('radio', { name: 'OpenCode' })).toBeEnabled();
  expect(screen.getByRole('radio', { name: 'Pi' })).toBeEnabled();
  expect(screen.getByRole('radio', { name: 'Codex' })).toBeEnabled();
  expect(await within(yourKey()).findByText('You have no key.')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Create key' })).not.toBeInTheDocument();

  await selectCatalog();
  fireEvent.click(screen.getByRole('button', { name: 'Create key' }));
  expect(await screen.findByText(/Copy your key now/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Use an existing token' })).not.toBeInTheDocument();
  expect(backend.post).toHaveBeenCalledWith(
    KEY_URL,
    undefined,
    expect.objectContaining({ showErrorAlert: false, hideFromInspector: true, retry: 0 })
  );
  await copy('key', ISSUED_TOKEN);
  await copy(
    'environment variables',
    `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='${ISSUED_TOKEN}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
  );

  const tablist = screen.getByRole('tablist', { name: 'Configuration method' });
  const shellTab = within(tablist).getByRole('tab', { name: 'Environment variables' });
  const settingsTab = within(tablist).getByRole('tab', { name: 'Settings file' });
  expect(shellTab).toHaveAttribute('tabindex', '0');
  expect(settingsTab).toHaveAttribute('tabindex', '-1');
  shellTab.focus();
  fireEvent.keyDown(shellTab, { key: 'ArrowRight' });
  expect(settingsTab).toHaveFocus();
  expect(settingsTab).toHaveAttribute('aria-selected', 'true');
  expect(screen.getByRole('tabpanel', { name: 'Settings file' })).toBeInTheDocument();
  await copy(
    'settings',
    `{
  "env": {
    "ANTHROPIC_BASE_URL": "${TEAM_URL}",
    "ANTHROPIC_AUTH_TOKEN": "${ISSUED_TOKEN}",
    "ANTHROPIC_API_KEY": "",
    "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"
  }
}`
  );
  expect(screen.getByText('/status')).toBeInTheDocument();
  expect(screen.getByText(/choose a model from your catalog/)).toHaveTextContent(
    'Run /model to choose a model from your catalog, then send a prompt.'
  );
  expect(await within(yourKey()).findByText(/Last used: Never/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /Create key|Replace key/ })).not.toBeInTheDocument();
  expect(screen.queryByText(REPLACE_WARNING)).not.toBeInTheDocument();

  await selectCatalog('sandbox');
  await copy(
    'settings',
    JSON.stringify(
      {
        env: {
          ANTHROPIC_BASE_URL: `https://grafana.example${CATALOGS_URL}/sandbox`,
          ANTHROPIC_AUTH_TOKEN: ISSUED_TOKEN,
          ANTHROPIC_API_KEY: '',
          CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: '1',
        },
      },
      null,
      2
    )
  );
  expect(backend.post).toHaveBeenCalledTimes(1);
  expect(backend.delete).not.toHaveBeenCalled();
  expect(new Set(backend.get.mock.calls.map(([url]) => url))).toEqual(new Set([KEY_URL, CATALOGS_URL]));

  page.unmount();
  render(<ConnectCodingAgent />);
  await selectCatalog();
  expect(await screen.findByRole('button', { name: 'Replace key' })).toBeEnabled();
  expect(screen.getByText(REPLACE_WARNING)).toBeInTheDocument();
  expect(document.body).not.toHaveTextContent(ISSUED_TOKEN);
});

test('copies OpenCode configuration from the selected catalog while keeping one key', async () => {
  view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: { ...KEY, lastUsedAt: null } });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
  await selectCatalog();
  expect(screen.queryByRole('button', { name: 'Copy OpenCode configuration' })).not.toBeInTheDocument();
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));

  expect(await screen.findByRole('heading', { name: 'Configure OpenCode' })).toBeInTheDocument();
  expect(await screen.findByText('~/.config/opencode/opencode.json')).toBeInTheDocument();
  expect(screen.getByText('/models')).toBeInTheDocument();
  await copy('OpenCode token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);

  const expectedSettings = (baseURL: string, models: Record<string, { name: string }>) =>
    JSON.stringify(
      {
        $schema: 'https://opencode.ai/config.json',
        providers: {
          'grafana-ai-gateway': {
            name: 'Grafana AI Gateway',
            package: '@opencode/ai/providers/openai-compatible',
            settings: { baseURL, apiKey: '{env:GRAFANA_AI_GATEWAY_TOKEN}' },
            models,
          },
        },
      },
      null,
      2
    );
  await copy(
    'OpenCode configuration',
    expectedSettings(`${TEAM_URL}/v1`, {
      'team-sonnet': { name: 'Team Sonnet' },
      'team-haiku': { name: 'Team Haiku' },
    })
  );

  fireEvent.click(screen.getByRole('radio', { name: 'Claude Code' }));
  expect(screen.queryByRole('button', { name: 'Copy OpenCode token export' })).not.toBeInTheDocument();
  expect(screen.getByRole('tab', { name: 'Environment variables' })).toBeInTheDocument();
  fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
  await selectCatalog('sandbox');
  await screen.findByRole('button', { name: 'Copy OpenCode configuration' });
  await copy(
    'OpenCode configuration',
    expectedSettings(`https://grafana.example${CATALOGS_URL}/sandbox/v1`, {
      'sandbox/review': { name: 'Sandbox "Review" {env:LABEL} {file:label}' },
      'sandbox/review-latest': { name: 'sandbox/review-latest' },
    })
      .replace('{env:LABEL}', '\\u007benv:LABEL}')
      .replace('{file:label}', '\\u007bfile:label}')
  );
  await copy('OpenCode token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);
  expect(list).toHaveBeenCalledTimes(1);
  expect(backend.post).toHaveBeenCalledTimes(1);
  expect(backend.delete).not.toHaveBeenCalled();
  expect(listModels.mock.calls.map(([url]) => url)).toEqual([modelsURL('team'), modelsURL('sandbox')]);
});

test('copies Pi configuration from the selected catalog with the same key as OpenCode', async () => {
  view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: { ...KEY, lastUsedAt: null } });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  await screen.findByRole('button', { name: 'Copy OpenCode token export' });
  const tokenExport = `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`;
  await copy('OpenCode token export', tokenExport);
  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));

  expect(screen.getByRole('heading', { name: 'Configure Pi' })).toBeInTheDocument();
  expect(screen.getByText('~/.pi/agent/models.json')).toBeInTheDocument();
  expect(screen.getByText('/model')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Copy OpenCode configuration' })).not.toBeInTheDocument();
  await copy('Pi token export', tokenExport);

  const expected = (baseUrl: string, models: Array<{ id: string; name: string }>) =>
    JSON.stringify(
      {
        providers: {
          'grafana-ai-gateway': { baseUrl, api: 'openai-completions', apiKey: '$GRAFANA_AI_GATEWAY_TOKEN', models },
        },
      },
      null,
      2
    );
  await copy(
    'Pi configuration',
    expected(`${TEAM_URL}/v1`, [
      { id: 'team-sonnet', name: 'Team Sonnet' },
      { id: 'team-haiku', name: 'Team Haiku' },
    ])
  );
  await selectCatalog('sandbox');
  await screen.findByRole('button', { name: 'Copy Pi configuration' });
  await copy(
    'Pi configuration',
    expected(`https://grafana.example${CATALOGS_URL}/sandbox/v1`, [
      { id: 'sandbox/review', name: 'Sandbox "Review" {env:LABEL} {file:label}' },
      { id: 'sandbox/review-latest', name: 'sandbox/review-latest' },
    ])
  );
  await copy('Pi token export', tokenExport);
  expect(list).toHaveBeenCalledTimes(1);
  expect(backend.post).toHaveBeenCalledTimes(1);
  expect(backend.delete).not.toHaveBeenCalled();
  expect(listModels.mock.calls.map(([url]) => url)).toEqual([modelsURL('team'), modelsURL('sandbox')]);
});

test('offers the Pi configuration with a pasted token when key issuance is unavailable', async () => {
  view.mockRejectedValue(UNSUPPORTED);
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
  await selectCatalog();
  expect(screen.queryByRole('button', { name: 'Copy Pi configuration' })).not.toBeInTheDocument();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: ' example-token ' } });

  expect(await screen.findByRole('button', { name: 'Copy Pi configuration' })).toBeEnabled();
  await copy('Pi token export', "export GRAFANA_AI_GATEWAY_TOKEN='example-token'");
  expect(backend.post).not.toHaveBeenCalled();
});

test('copies every page of a serve-all catalog to OpenCode and Pi', async () => {
  const first = [
    { id: 'demo/model-a', display_name: 'Model A' },
    { id: 'demo/model-b', display_name: 'Model B' },
  ];
  const last = [{ id: 'demo/model-c', display_name: 'Model C' }];
  let finishListing!: (page: ReturnType<typeof modelPage>) => void;
  view.mockRejectedValue(UNSUPPORTED);
  list.mockResolvedValue({ items: [{ metadata: { name: 'all' }, spec: { models: {} } }] });
  listModels.mockResolvedValueOnce(modelPage(first, true)).mockReturnValueOnce(
    new Promise((resolve) => {
      finishListing = resolve;
    })
  );
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'OpenCode' }));
  await selectCatalog('all');
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });

  const options = {
    headers: { 'anthropic-version': '2023-06-01' },
    showErrorAlert: false,
    abortSignal: expect.any(AbortSignal),
  };
  await waitFor(() => expect(listModels).toHaveBeenCalledTimes(2));
  expect(backend.get).toHaveBeenCalledWith(modelsURL('all'), { limit: 1000 }, undefined, options);
  expect(backend.get).toHaveBeenLastCalledWith(
    modelsURL('all'),
    { limit: 1000, after_id: 'demo/model-b' },
    undefined,
    options
  );
  expect(screen.getByText('Loading catalog models…')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Copy OpenCode configuration' })).not.toBeInTheDocument();
  expect(screen.queryByText('/models')).not.toBeInTheDocument();
  finishListing(modelPage(last));

  const models = [...first, ...last].map(({ id, display_name }) => ({ id, name: display_name }));
  fireEvent.click(await screen.findByRole('button', { name: 'Copy OpenCode configuration' }));
  await waitFor(() => expect(clipboard).toHaveBeenCalledTimes(1));
  expect(Object.entries(JSON.parse(clipboard.mock.lastCall![0]).providers['grafana-ai-gateway'].models)).toEqual(
    models.map(({ id, name }) => [id, { name }])
  );

  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
  fireEvent.click(screen.getByRole('button', { name: 'Copy Pi configuration' }));
  await waitFor(() => expect(clipboard).toHaveBeenCalledTimes(2));
  expect(JSON.parse(clipboard.mock.lastCall![0]).providers['grafana-ai-gateway'].models).toEqual(models);
  expect(listModels).toHaveBeenCalledTimes(2);
});

test('ignores a listing that finishes after the user changes catalogs', async () => {
  let finishListing!: (page: ReturnType<typeof modelPage>) => void;
  view.mockRejectedValue(UNSUPPORTED);
  listModels.mockReturnValueOnce(
    new Promise((resolve) => {
      finishListing = resolve;
    })
  );
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
  await selectCatalog();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });
  expect(screen.getByText('Loading catalog models…')).toBeInTheDocument();

  await selectCatalog('sandbox');
  await screen.findByRole('button', { name: 'Copy Pi configuration' });
  await act(async () => finishListing(modelPage([{ id: 'stale', display_name: 'Stale model' }], true)));

  expect(listModels.mock.calls.map(([url]) => url)).toEqual([modelsURL('team'), modelsURL('sandbox')]);
  expect(screen.getByText(/sandbox\/review/)).toBeInTheDocument();
  expect(screen.queryByText(/Stale model/)).not.toBeInTheDocument();
});

test('retries from the first page when a later model listing request fails', async () => {
  view.mockRejectedValue(UNSUPPORTED);
  listModels
    .mockResolvedValueOnce(modelPage([{ id: 'partial', display_name: 'Partial model' }], true))
    .mockRejectedValueOnce({ status: 500 });
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
  await selectCatalog();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });

  expect(await screen.findByText('Could not load catalog models')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Copy Pi configuration' })).not.toBeInTheDocument();
  expect(screen.queryByText('/model')).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Copy Pi configuration' }));
  await waitFor(() => expect(clipboard).toHaveBeenCalledTimes(1));
  expect(JSON.parse(clipboard.mock.lastCall![0]).providers['grafana-ai-gateway'].models).toEqual([
    { id: 'team-sonnet', name: 'Team Sonnet' },
    { id: 'team-haiku', name: 'Team Haiku' },
  ]);
  expect(listModels.mock.calls).toEqual([
    [modelsURL('team'), { limit: 1000 }],
    [modelsURL('team'), { limit: 1000, after_id: 'partial' }],
    [modelsURL('team'), { limit: 1000 }],
  ]);
});

test('copies the Codex recipe without headers when usage tracking is unavailable', async () => {
  view.mockRejectedValue(UNSUPPORTED);
  render(<ConnectCodingAgent />);
  fireEvent.click(screen.getByRole('radio', { name: 'Codex' }));
  await selectCatalog();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });
  await screen.findByRole('button', { name: 'Copy Codex configuration' });

  await copy('Codex configuration', codexTOML('team-sonnet'));
  await copy('Codex token export', "export GRAFANA_AI_GATEWAY_TOKEN='example-token'");
  expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
  expect(screen.getByText('codex', { exact: true })).toBeInTheDocument();
});

test.each([
  ['OpenCode', 'add-a-served-model-id-manually'],
  ['Pi', 'add-a-served-model-id-manually-in-pi'],
  ['Codex', 'add-a-served-model-id-manually-in-codex'],
])('links to manual %s setup when the catalog listing is empty', async (agent, anchor) => {
  setAgentObservabilityEnabled(true);
  view.mockRejectedValue(UNSUPPORTED);
  listModels.mockResolvedValue(modelPage([]));
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: agent }));
  await selectCatalog();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });

  expect(await screen.findByText(/This catalog has no configured model to copy/)).toBeInTheDocument();
  expect(screen.queryByRole('heading', { name: 'Usage tracking' })).not.toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'add a served model ID manually' })).toHaveAttribute(
    'href',
    expect.stringMatching(new RegExp(`connect-coding-agents\\.md#${anchor}$`))
  );
  expect(screen.queryByRole('button', { name: `Copy ${agent} configuration` })).not.toBeInTheDocument();
  expect(screen.queryByRole('combobox', { name: 'Default model' })).not.toBeInTheDocument();
  if (agent !== 'OpenCode') {
    await copy(`${agent} token export`, "export GRAFANA_AI_GATEWAY_TOKEN='example-token'");
  }

  fireEvent.click(screen.getByRole('radio', { name: 'Claude Code' }));
  expect(screen.queryByRole('link', { name: 'add a served model ID manually' })).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Copy environment variables' })).toBeEnabled();
});

test('warns before replacement, then revokes with confirmation and clears the issued token', async () => {
  const replacement = { createdAt: '2026-10-03T11:00:00Z', lastUsedAt: null };
  let resolveMetadata!: (result: { key: typeof replacement }) => void;
  const replacementMetadata = new Promise((resolve) => (resolveMetadata = resolve));
  view.mockResolvedValueOnce({ key: KEY }).mockReturnValueOnce(replacementMetadata).mockResolvedValue({ key: null });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  backend.delete.mockResolvedValue(undefined);
  render(<ConnectCodingAgent />);

  expect((await within(yourKey()).findByText(/Created:/)).querySelector('time')).toHaveAttribute(
    'datetime',
    KEY.createdAt
  );
  expect(
    within(yourKey())
      .getByText(/Last used:/)
      .querySelector('time')
  ).toHaveAttribute('datetime', KEY.lastUsedAt);
  await selectCatalog();
  expect(screen.getByText(REPLACE_WARNING)).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Replace key' }));
  expect(await screen.findByRole('button', { name: 'Copy key' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: 'Replace key' })).not.toBeInTheDocument();
  expect(screen.queryByText(REPLACE_WARNING)).not.toBeInTheDocument();
  await act(async () => resolveMetadata({ key: replacement }));
  await waitFor(() =>
    expect(
      within(yourKey())
        .getByText(/Created:/)
        .querySelector('time')
    ).toHaveAttribute('datetime', replacement.createdAt)
  );
  expect(screen.queryByRole('button', { name: 'Replace key' })).not.toBeInTheDocument();
  expect(screen.queryByText(REPLACE_WARNING)).not.toBeInTheDocument();

  fireEvent.click(within(yourKey()).getByRole('button', { name: 'Revoke' }));
  expect(backend.delete).not.toHaveBeenCalled();
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke key' }));
  expect(await within(yourKey()).findByText('You have no key.')).toBeInTheDocument();
  expect(backend.delete).toHaveBeenCalledWith(
    KEY_URL,
    undefined,
    expect.objectContaining({ hideFromInspector: true, retry: 0 })
  );
  expect(screen.queryByRole('button', { name: 'Copy key' })).not.toBeInTheDocument();
  expect(screen.queryByRole('tab', { name: 'Settings file' })).not.toBeInTheDocument();
  expect(document.body).not.toHaveTextContent(ISSUED_TOKEN);
});

test('keeps a pasted token and the selected catalog after revoking the issued key', async () => {
  view.mockResolvedValueOnce({ key: KEY }).mockResolvedValue({ key: null });
  let finishRevoke!: () => void;
  backend.delete.mockReturnValue(new Promise<void>((resolve) => (finishRevoke = resolve)));
  render(<ConnectCodingAgent />);

  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Use an existing token' }));
  const token = 'example-manual-token';
  fireEvent.change(screen.getByLabelText('Service account token'), { target: { value: token } });

  fireEvent.click(within(yourKey()).getByRole('button', { name: 'Revoke' }));
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke key' }));
  await waitFor(() => expect(backend.delete).toHaveBeenCalledTimes(1));
  await selectCatalog('sandbox');
  await act(async () => finishRevoke());

  expect(await within(yourKey()).findByText('You have no key.')).toBeInTheDocument();
  expect(screen.getByLabelText('Service account token')).toHaveValue(token);
  await copy(
    'environment variables',
    `export ANTHROPIC_BASE_URL='https://grafana.example${CATALOGS_URL}/sandbox'\nexport ANTHROPIC_AUTH_TOKEN='${token}'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
  );
});

test('offers replacement only after explicitly retrying key status in the issued-key view', async () => {
  view
    .mockResolvedValueOnce({ key: null })
    .mockRejectedValueOnce({ status: 502, data: { code: 'grafana_error' } })
    .mockResolvedValue({ key: KEY });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  render(<ConnectCodingAgent />);

  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  const retry = await within(yourKey()).findByRole('button', { name: 'Try again' });
  expect(screen.queryByRole('button', { name: /Create key|Replace key/ })).not.toBeInTheDocument();
  expect(screen.queryByText(REPLACE_WARNING)).not.toBeInTheDocument();
  fireEvent.click(retry);
  expect(await screen.findByRole('button', { name: 'Replace key' })).toBeEnabled();
  expect(screen.getByText(REPLACE_WARNING)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Copy key' })).toBeEnabled();
});

test('does not load setup for a Viewer without invoke permission', () => {
  signInAs(OrgRole.Viewer, [CatalogActions.Read]);
  render(<ConnectCodingAgent />);
  expect(screen.getByText(NO_ACCESS)).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  expect(backend.get).not.toHaveBeenCalled();
});

test.each([
  ['Grafana', { kind: 'Status' }],
  ['the Gateway', { code: 'permission_denied' }],
])('stops setup when %s refuses the key request', async (_, data) => {
  view.mockRejectedValue({ status: 403, data });
  render(<ConnectCodingAgent />);
  expect(await screen.findByText(NO_ACCESS)).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Use an existing token' })).not.toBeInTheDocument();
});

test.each(['read', 'create', 'revoke'])('falls back to a pasted token when %s returns 501', async (action) => {
  if (action === 'read') {
    view.mockRejectedValue(UNSUPPORTED);
  } else if (action === 'create') {
    backend.post.mockRejectedValue(UNSUPPORTED);
  } else {
    view.mockResolvedValue({ key: KEY });
    backend.delete.mockRejectedValue(UNSUPPORTED);
  }
  render(<ConnectCodingAgent />);
  await selectCatalog();
  if (action === 'create') {
    fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  } else if (action === 'revoke') {
    fireEvent.click(await within(yourKey()).findByRole('button', { name: 'Revoke' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke key' }));
  }
  expect(await screen.findByRole('heading', { name: 'Add a service account token' })).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Your key' })).not.toBeInTheDocument();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'invoke model catalogs' })).toHaveAttribute(
    'href',
    expect.stringMatching(/connect-coding-agents\.md#get-a-service-account-token$/)
  );
  expect(screen.getByText('Your configuration appears here once you add a token.')).toBeInTheDocument();
  expect(screen.getByText('Ask a Grafana administrator for a token.')).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'Create a service account' })).not.toBeInTheDocument();
  const input = screen.getByLabelText('Service account token');
  expect(input).toHaveAttribute('type', 'password');
  fireEvent.change(input, { target: { value: 'example-existing-token' } });
  await copy(
    'environment variables',
    `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='example-existing-token'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
  );
  expect(screen.getByText(/Never put your token in a project/)).toBeInTheDocument();
  expect(screen.queryByText(/Never put your key in a project/)).not.toBeInTheDocument();
  expect(screen.getByText(/Check the token and make sure/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /Create key|Replace key|Revoke/ })).not.toBeInTheDocument();
  expect(backend.post).toHaveBeenCalledTimes(action === 'create' ? 1 : 0);
});

test.each([false, true])(
  'shows the token form before catalog selection with create permission %s',
  async (canCreate) => {
    view.mockRejectedValue(UNSUPPORTED);
    signInAs(OrgRole.Editor, [
      CatalogActions.Read,
      CatalogActions.Invoke,
      ...(canCreate ? ['serviceaccounts:create'] : []),
    ]);
    render(<ConnectCodingAgent />);

    const input = await screen.findByLabelText('Service account token');
    expect(screen.queryByRole('region', { name: 'Your key' })).not.toBeInTheDocument();
    expect(Boolean(screen.queryByRole('link', { name: 'Create a service account' }))).toBe(canCreate);
    expect(Boolean(screen.queryByText('Ask a Grafana administrator for a token.'))).toBe(!canCreate);
    fireEvent.change(input, { target: { value: 'example-existing-token' } });
    expect(screen.getByText('Choose a catalog to see your configuration.')).toBeInTheDocument();
    expect(screen.queryByRole('tablist')).not.toBeInTheDocument();
    await selectCatalog();
    expect(screen.getByRole('tablist', { name: 'Configuration method' })).toBeInTheDocument();
  }
);

test('waits for key status before showing the token-only form and authorized create shortcut', async () => {
  let rejectStatus!: (error: typeof UNSUPPORTED) => void;
  view.mockReturnValue(new Promise((_, reject) => (rejectStatus = reject)));
  signInAs(OrgRole.Editor, [CatalogActions.Read, CatalogActions.Invoke, 'serviceaccounts:create']);
  render(<ConnectCodingAgent />);
  await selectCatalog();

  expect(screen.getByText('Loading key status…')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Create key' })).not.toBeInTheDocument();
  expect(screen.queryByLabelText('Service account token')).not.toBeInTheDocument();
  await act(async () => rejectStatus(UNSUPPORTED));

  expect(screen.queryByText('Loading key status…')).not.toBeInTheDocument();
  expect(screen.getByLabelText('Service account token')).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Create a service account' })).toHaveAttribute(
    'href',
    '/grafana/org/serviceaccounts/create'
  );
  expect(screen.queryByText('Ask a Grafana administrator for a token.')).not.toBeInTheDocument();
});

test('uses a pasted token without creating a key and safely quotes it for the shell', async () => {
  render(<ConnectCodingAgent />);
  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Use an existing token' }));
  const token = `example-'$value!"\\`;
  fireEvent.change(screen.getByLabelText('Service account token'), { target: { value: token } });
  await copy(
    'environment variables',
    `export ANTHROPIC_BASE_URL='${TEAM_URL}'\nexport ANTHROPIC_AUTH_TOKEN='example-'\\''$value!"\\'\nexport ANTHROPIC_API_KEY=""\nexport CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY='1'`
  );
  fireEvent.click(screen.getByRole('tab', { name: 'Settings file' }));
  fireEvent.click(screen.getByRole('button', { name: 'Copy settings' }));
  await waitFor(() => expect(JSON.parse(clipboard.mock.lastCall![0]).env.ANTHROPIC_AUTH_TOKEN).toBe(token));
  expect(backend.post).not.toHaveBeenCalled();
});

test('reloads metadata after a failed replacement that removed the previous key', async () => {
  view.mockResolvedValueOnce({ key: KEY }).mockResolvedValue({ key: null });
  backend.post.mockRejectedValue({ status: 502, data: { code: 'grafana_error', message: 'upstream diagnostic' } });
  render(<ConnectCodingAgent />);
  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Replace key' }));
  expect(await screen.findByText('Could not create a key. Try again.')).toBeInTheDocument();
  expect(await within(yourKey()).findByText('You have no key.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Create key' })).toBeEnabled();
  expect(document.body).not.toHaveTextContent('upstream diagnostic');
});

test('explains what an admin must check when key creation returns account_unusable', async () => {
  backend.post.mockRejectedValue({ status: 409, data: { code: 'account_unusable' } });
  render(<ConnectCodingAgent />);

  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  expect(await screen.findByText(UNUSABLE_ACCOUNT_MESSAGE)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Revoke' })).not.toBeInTheDocument();
});

test('can revoke an existing key after replacement returns account_unusable', async () => {
  view.mockResolvedValueOnce({ key: KEY }).mockResolvedValue({ key: null });
  backend.post.mockRejectedValue({ status: 409, data: { code: 'account_unusable' } });
  backend.delete.mockResolvedValue(undefined);
  render(<ConnectCodingAgent />);

  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Replace key' }));
  expect(await screen.findByText(UNUSABLE_ACCOUNT_MESSAGE)).toBeInTheDocument();
  expect(
    within(yourKey())
      .getByText(/Created:/)
      .querySelector('time')
  ).toHaveAttribute('datetime', KEY.createdAt);
  expect(
    within(screen.getByRole('list', { name: 'Set up a coding agent' })).getByText(UNUSABLE_ACCOUNT_MESSAGE)
  ).toBeInTheDocument();
  expect(view).toHaveBeenCalledTimes(1);

  fireEvent.click(within(yourKey()).getByRole('button', { name: 'Revoke' }));
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke key' }));
  expect(await within(yourKey()).findByText('You have no key.')).toBeInTheDocument();
  expect(backend.delete).toHaveBeenCalledWith(KEY_URL, undefined, expect.anything());
  expect(screen.queryByText(UNUSABLE_ACCOUNT_MESSAGE)).not.toBeInTheDocument();
});

test('stops offering an issued token if revocation reports account_unusable', async () => {
  view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: KEY });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  backend.delete.mockRejectedValue({ status: 409, data: { code: 'account_unusable' } });
  render(<ConnectCodingAgent />);

  await selectCatalog();
  fireEvent.click(await screen.findByRole('button', { name: 'Create key' }));
  expect(await screen.findByRole('button', { name: 'Copy key' })).toBeEnabled();
  fireEvent.click(await within(yourKey()).findByRole('button', { name: 'Revoke' }));
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke key' }));
  expect(await screen.findByText(UNUSABLE_ACCOUNT_MESSAGE)).toBeInTheDocument();
  expect(document.body).not.toHaveTextContent(ISSUED_TOKEN);
  expect(screen.queryByRole('tabpanel')).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Use an existing token' })).toBeEnabled();
});

test('links an empty-catalog creator to the create page under the Grafana subpath', async () => {
  signInAs(OrgRole.Editor, [CatalogActions.Read, CatalogActions.Invoke, CatalogActions.Create]);
  list.mockResolvedValue({ items: [] });
  render(<ConnectCodingAgent />);
  expect(await screen.findByRole('link', { name: 'New catalog' })).toHaveAttribute(
    'href',
    '/grafana/a/grafana-aigateway-app/catalogs/new'
  );
});
