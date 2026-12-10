import React from 'react';
import { OrgRole } from '@grafana/data';
import { getBackendSrv, PluginPageProps } from '@grafana/runtime';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import ConnectCodingAgent from './ConnectCodingAgent';
import { CatalogActions } from '../permissions';
import { chooseOption, signInAs } from '../testUtils';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appUrl: 'https://grafana.example/grafana/', appSubUrl: '/grafana', namespace: 'stacks-123' },
  getBackendSrv: jest.fn(),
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
const KEY = { createdAt: '2026-10-01T12:04:00Z', lastUsedAt: '2026-10-02T12:40:00Z' };
const ISSUED_TOKEN = 'example-new-token';
const UNSUPPORTED = { status: 501, data: { code: 'unsupported' } };
const NO_ACCESS = 'Ask a Grafana administrator for the Editor role or, where available, the Model invoker role.';
const REPLACE_WARNING = /stops the old one from working immediately.+without a key; try again/;
const UNUSABLE_ACCOUNT_MESSAGE = 'Ask a Grafana administrator to check the coding-agent-<uid> service account.';

const view = jest.fn();
const list = jest.fn();
const backend = { get: jest.fn(), post: jest.fn(), delete: jest.fn() };
const clipboard = jest.fn();

beforeEach(() => {
  [view, list, clipboard, ...Object.values(backend)].forEach((mock) => mock.mockReset());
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
        spec: { models: { 'sandbox/review': { name: 'Sandbox "Review" {env:LABEL} {file:label}' } } },
      },
    ],
  });
  backend.get.mockImplementation((url) => {
    switch (url) {
      case KEY_URL:
        return view();
      case CATALOGS_URL:
        return list();
      default:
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

async function selectCatalog(name = 'team') {
  chooseOption(await screen.findByRole('combobox', { name: 'Catalog' }), name);
}

async function copy(name: string, expected: string) {
  clipboard.mockClear();
  fireEvent.click(screen.getByRole('button', { name: `Copy ${name}` }));
  await waitFor(() => expect(clipboard).toHaveBeenLastCalledWith(expected));
}

function yourKey() {
  return screen.getByRole('region', { name: 'Your key' });
}

test('creates a key and copies the exact Claude Code configuration for the selected catalog', async () => {
  view.mockResolvedValueOnce({ key: null }).mockResolvedValue({ key: { ...KEY, lastUsedAt: null } });
  backend.post.mockResolvedValue({ token: ISSUED_TOKEN });
  const page = render(<ConnectCodingAgent />);

  expect(screen.getByRole('heading', { name: 'Connect coding agent' })).toBeInTheDocument();
  expect(screen.getByText('Preview')).toBeInTheDocument();
  expect(screen.getByRole('radio', { name: 'Claude Code' })).toBeChecked();
  expect(screen.getByRole('radio', { name: 'OpenCode' })).toBeEnabled();
  expect(screen.getByRole('radio', { name: 'Pi' })).toBeEnabled();
  expect(screen.getByRole('radio', { name: 'Codex' })).toBeDisabled();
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
  await copy(
    'OpenCode configuration',
    expectedSettings(`https://grafana.example${CATALOGS_URL}/sandbox/v1`, {
      'sandbox/review': { name: 'Sandbox "Review" {env:LABEL} {file:label}' },
    })
      .replace('{env:LABEL}', '\\u007benv:LABEL}')
      .replace('{file:label}', '\\u007bfile:label}')
  );
  await copy('OpenCode token export', `export GRAFANA_AI_GATEWAY_TOKEN='${ISSUED_TOKEN}'`);
  expect(list).toHaveBeenCalledTimes(1);
  expect(backend.post).toHaveBeenCalledTimes(1);
  expect(backend.delete).not.toHaveBeenCalled();
  expect(new Set(backend.get.mock.calls.map(([url]) => url))).toEqual(new Set([KEY_URL, CATALOGS_URL]));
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
  await copy(
    'Pi configuration',
    expected(`https://grafana.example${CATALOGS_URL}/sandbox/v1`, [
      { id: 'sandbox/review', name: 'Sandbox "Review" {env:LABEL} {file:label}' },
    ])
  );
  await copy('Pi token export', tokenExport);
  expect(list).toHaveBeenCalledTimes(1);
  expect(backend.post).toHaveBeenCalledTimes(1);
  expect(backend.delete).not.toHaveBeenCalled();
  expect(new Set(backend.get.mock.calls.map(([url]) => url))).toEqual(new Set([KEY_URL, CATALOGS_URL]));
});

test('offers the Pi configuration with a pasted token when key issuance is unavailable', async () => {
  view.mockRejectedValue(UNSUPPORTED);
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: 'Pi' }));
  await selectCatalog();
  expect(screen.queryByRole('button', { name: 'Copy Pi configuration' })).not.toBeInTheDocument();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: ' example-token ' } });

  expect(screen.getByRole('button', { name: 'Copy Pi configuration' })).toBeEnabled();
  await copy('Pi token export', "export GRAFANA_AI_GATEWAY_TOKEN='example-token'");
  expect(backend.post).not.toHaveBeenCalled();
});

test.each([
  ['OpenCode', 'add-a-served-model-id-manually'],
  ['Pi', 'add-a-served-model-id-manually-in-pi'],
])('links to manual %s setup when the catalog has no configured models', async (agent, anchor) => {
  view.mockRejectedValue(UNSUPPORTED);
  list.mockResolvedValue({ items: [{ metadata: { name: 'team' }, spec: { models: {} } }] });
  render(<ConnectCodingAgent />);

  fireEvent.click(screen.getByRole('radio', { name: agent }));
  await selectCatalog();
  fireEvent.change(await screen.findByLabelText('Service account token'), { target: { value: 'example-token' } });

  expect(screen.getByText(/This catalog has no configured model to copy/)).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'add a served model ID manually' })).toHaveAttribute(
    'href',
    expect.stringMatching(new RegExp(`connect-coding-agents\\.md#${anchor}$`))
  );
  expect(screen.queryByRole('button', { name: `Copy ${agent} configuration` })).not.toBeInTheDocument();
  if (agent === 'Pi') {
    await copy('Pi token export', "export GRAFANA_AI_GATEWAY_TOKEN='example-token'");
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
