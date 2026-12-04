import React from 'react';
import { OrgRole } from '@grafana/data';
import { config } from '@grafana/runtime';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { signInAs } from '../testUtils';
import { CodingAgentSetup } from './CodingAgentSetup';
import ConnectCodingAgents from './ConnectCodingAgents';

jest.mock('../api/modelCatalogs', () => ({ discoverCatalogModels: jest.fn(), listModelCatalogs: jest.fn() }));
jest.mock('./CodingAgentSetup', () => {
  const actual = jest.requireActual('./CodingAgentSetup');
  return { ...actual, CodingAgentSetup: jest.fn(actual.CodingAgentSetup) };
});
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    appUrl: 'https://grafana.example/nested/grafana/',
    appSubUrl: '/nested/grafana',
    namespace: 'stacks/test?#',
  },
}));
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  Combobox: ({
    id,
    options,
    value,
    onChange,
  }: {
    id: string;
    options: Array<{ value: string; label: string }>;
    value: string | null;
    onChange: (option: { value: string }) => void;
  }) => (
    <select
      id={id}
      value={value ?? ''}
      onChange={(event) => {
        const option = options.find(({ value }) => value === event.target.value);
        if (option) {
          onChange(option);
        }
      }}
    >
      <option value="" disabled>
        Choose an option
      </option>
      {options.map(({ value, label }) => (
        <option key={value} value={value}>
          {label}
        </option>
      ))}
    </select>
  ),
}));

const list = jest.mocked(listModelCatalogs);
const discover = jest.mocked(discoverCatalogModels);
const setup = jest.mocked(CodingAgentSetup);
const catalogs = ['first', 'second'].map((name) => ({
  apiVersion: 'aigateway.ext.grafana.app/v1alpha1',
  kind: 'ModelCatalog',
  metadata: { name, namespace: 'stacks/test?#' },
  spec: {
    providers: {},
    models: { 'stored-not-discovered': { name: 'Private', primary: { provider: 'provider', model: 'native' } } },
  },
}));
const models: DiscoveredCatalogModel[] = [{ id: 'balanced', gateway: { aliases: ['team'] } }];

async function choose(label: string, value: string) {
  const picker = await screen.findByRole('combobox', { name: label });
  await act(async () => {
    fireEvent.change(picker, { target: { value } });
  });
}

function serverError(status: number) {
  return { status, data: { message: 'private server details' } };
}

function expectNoSetup() {
  expect(setup).not.toHaveBeenCalled();
  expect(screen.queryByRole('button', { name: /copy claude code launch/i })).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /copy access request/i })).not.toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Agent Observability (optional)' })).not.toBeInTheDocument();
}

describe('Connect coding agents', () => {
  beforeEach(() => {
    list.mockReset().mockResolvedValue(catalogs);
    discover.mockReset().mockResolvedValue(models);
    setup.mockClear();
    config.appUrl = 'https://grafana.example/nested/grafana/';
    config.namespace = 'stacks/test?#';
    signInAs(OrgRole.Editor, [CatalogActions.Read, ...Object.values(CatalogConnectionActions)]);
  });

  test('refuses catalog access without read permission even for an Admin', () => {
    signInAs(OrgRole.Admin, Object.values(CatalogConnectionActions));
    render(<ConnectCodingAgents />);
    expect(screen.getByText("You can't view model catalogs")).toBeVisible();
    expect(list).not.toHaveBeenCalled();
    expect(discover).not.toHaveBeenCalled();
    expectNoSetup();
  });

  test('Viewer can choose the catalog but is guided to ask for its discovery permission', async () => {
    signInAs(OrgRole.Viewer, [CatalogActions.Read]);
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    expect(screen.getByText('You can read catalogs but not discover their models')).toBeVisible();
    expect(screen.getByText(/permission to read the config for/)).toHaveTextContent('first');
    expect(discover).not.toHaveBeenCalled();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expectNoSetup();
  });

  test('defaults to one active guide and auto-selects a sole catalog and canonical model, not its alias', async () => {
    list.mockResolvedValueOnce([catalogs[0]]);
    render(<ConnectCodingAgents />);
    expect(screen.getByRole('region', { name: 'Claude Code setup' })).toBeVisible();
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('balanced');
    expect(screen.getByRole('option', { name: 'team (alias for balanced)' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /stored-not-discovered|native/ })).not.toBeInTheDocument();
    expect(discover).toHaveBeenCalledTimes(1);
    expect(discover).toHaveBeenCalledWith('first');
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({
      agent: 'claude-code',
      catalogName: 'first',
      modelSelector: 'balanced',
      catalogURL:
        'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks%2Ftest%3F%23/modelcatalogs/first',
      hasInvokeAction: true,
    });
    expect(screen.queryByRole('button', { name: /copy the url/i })).not.toBeInTheDocument();
    const capture = screen.getByRole('region', { name: 'Agent Observability (optional)' });
    const troubleshoot = screen.getByText('Troubleshoot, revoke access, or undo');
    expect(troubleshoot.compareDocumentPosition(capture) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(capture).getByRole('link', { name: 'Open Agent Observability setup' })).toHaveAttribute(
      'href',
      '/nested/grafana/a/grafana-agento11y-app/setup-coding-agent'
    );
    fireEvent.click(within(capture).getByText('Already configured'));
    const withCapture = within(capture).getByText(/command claude --setting-sources user/);
    const direct = screen.getByTestId('claude-code-launch-command');
    expect(withCapture.textContent?.replace('--setting-sources user', '--safe-mode')).toEqual(direct.textContent);
  });

  test('multiple candidates require explicit selection; switching guides retains the alias and uses the right action hint', async () => {
    signInAs(OrgRole.Editor, [
      CatalogActions.Read,
      CatalogConnectionActions.Discover,
      CatalogConnectionActions.ChatCompletions,
    ]);
    discover.mockResolvedValueOnce([...models, { id: 'other' }]);
    render(<ConnectCodingAgents />);
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
    expect(discover).not.toHaveBeenCalled();
    await choose('Saved model catalog', 'first');
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
    expectNoSetup();
    await choose('Model ID or alias', 'team');
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({
      agent: 'claude-code',
      catalogName: 'first',
      modelSelector: 'team',
      catalogURL:
        'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks%2Ftest%3F%23/modelcatalogs/first',
      hasInvokeAction: false,
    });
    expect(screen.getByRole('button', { name: 'Copy access request for your admin' })).toBeVisible();
    expect(screen.getByText(/Your terminal token is checked separately/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Copy Claude Code launch' })).toBeVisible();
    expect(screen.queryByRole('region', { name: 'Agent Observability (optional)' })).not.toBeInTheDocument();
    await choose('Coding agent', 'pi');
    expect(screen.getByRole('region', { name: 'Pi setup' })).toBeVisible();
    expect(screen.queryByRole('region', { name: 'Claude Code setup' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Agent Observability (optional)' })).not.toBeInTheDocument();
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ agent: 'pi', modelSelector: 'team', hasInvokeAction: true });
    await choose('Coding agent', 'codex');
    expect(screen.getByText(/requires a Responses endpoint/)).toBeVisible();
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ agent: 'codex', hasInvokeAction: false });
    await choose('Coding agent', 'claude-code');
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(screen.getByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('team');
    expect(discover).toHaveBeenCalledTimes(1);
    expect(list).toHaveBeenCalledTimes(1);
  });

  test.each([
    ['https://grafana.example/nested/grafana/', 'default', 'sonnet', 'Choose a different model ID or alias'],
    [
      'https://grafana.example/nested/grafana/',
      'stacks-123',
      'balanced',
      'Launch instructions are not available for this stack namespace',
    ],
    ['http://grafana.example/nested/grafana/', 'default', 'balanced', 'Use a secure Grafana URL'],
  ])(
    'does not offer capture when %s (%s, %s) cannot show direct instructions',
    async (appUrl, namespace, model, message) => {
      Object.assign(config, { appUrl, namespace });
      list.mockResolvedValueOnce([catalogs[0]]);
      discover.mockResolvedValueOnce([{ id: model }]);
      render(<ConnectCodingAgents />);
      expect(await screen.findByText(message)).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Copy Claude Code launch' })).not.toBeInTheDocument();
      expect(screen.queryByRole('region', { name: 'Agent Observability (optional)' })).not.toBeInTheDocument();
    }
  );

  test('catalog changes invalidate previous selections and ignore a superseded response', async () => {
    let finish!: (value: DiscoveredCatalogModel[]) => void;
    const delayed = new Promise<DiscoveredCatalogModel[]>((resolve) => {
      finish = resolve;
    });
    discover
      .mockResolvedValueOnce(models)
      .mockReturnValueOnce(delayed)
      .mockResolvedValueOnce([{ id: 'new' }]);
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    await choose('Model ID or alias', 'team');
    await choose('Saved model catalog', 'second');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    await choose('Saved model catalog', 'first');
    await act(async () => finish([{ id: 'stale' }]));
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('new');
    expect(screen.queryByRole('option', { name: /stale|team/ })).not.toBeInTheDocument();
  });

  test.each([
    [403, /permission to read the config for/],
    [404, /could not find/],
    [424, /could not use the saved configuration/],
    [501, /saved catalog API needed here is unavailable/],
  ])('handles discovery %s without leaking server details and can choose another catalog', async (status, message) => {
    discover.mockRejectedValueOnce(serverError(status));
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    expect(await screen.findByText(message)).toBeVisible();
    expect(screen.queryByText(/private server details/)).not.toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expectNoSetup();
    fireEvent.click(screen.getByRole('button', { name: 'Choose another catalog' }));
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveFocus();
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
  });

  test('refresh removes a deleted catalog without resetting the active agent', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce([]);
    render(<ConnectCodingAgents />);
    await screen.findByRole('button', { name: 'Copy Claude Code launch' });
    await choose('Coding agent', 'pi');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByText('No saved model catalogs in this namespace.')).toBeVisible();
    expect(screen.getByRole('region', { name: 'Pi setup' })).toBeVisible();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
  });

  test('refresh keeps a still-valid catalog and alias even if another catalog appears', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce(catalogs);
    render(<ConnectCodingAgents />);
    await choose('Model ID or alias', 'team');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(screen.queryByTestId('coding-agent-setup-result')).not.toBeInTheDocument();
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('team');
    expect(discover.mock.calls).toEqual([['first'], ['first']]);
  });

  test('refresh preselects the first available catalog after an empty list', async () => {
    list.mockResolvedValueOnce([]).mockResolvedValueOnce([catalogs[0]]);
    render(<ConnectCodingAgents />);
    await screen.findByText('No saved model catalogs in this namespace.');
    expect(discover).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('balanced');
    expect(discover.mock.calls).toEqual([['first']]);
  });

  test('refresh never switches a deleted catalog to its sole replacement', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce([catalogs[1]]);
    render(<ConnectCodingAgents />);
    await choose('Model ID or alias', 'team');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
    expect(screen.queryByTestId('coding-agent-setup-result')).not.toBeInTheDocument();
    expect(discover.mock.calls).toEqual([['first']]);
    await choose('Saved model catalog', 'second');
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('balanced');
    expect(discover.mock.calls).toEqual([['first'], ['second']]);
  });

  test.each([false, true])(
    'gates catalog management for unusable configuration (can update: %s)',
    async (canUpdate) => {
      signInAs(OrgRole.Editor, [
        CatalogActions.Read,
        CatalogConnectionActions.Discover,
        ...(canUpdate ? [CatalogActions.Update] : []),
      ]);
      list.mockResolvedValueOnce([catalogs[0]]);
      discover.mockRejectedValueOnce(serverError(424));
      render(<ConnectCodingAgents />);
      expect(await screen.findByText(/could not use the saved configuration/)).toBeVisible();
      if (canUpdate) {
        expect(screen.getByRole('link', { name: 'Manage catalog' })).toBeVisible();
      } else {
        expect(screen.queryByRole('link', { name: 'Manage catalog' })).not.toBeInTheDocument();
      }
      expectNoSetup();
    }
  );

  test.each([false, true])('gates manage links when a catalog has no models (can update: %s)', async (canUpdate) => {
    signInAs(OrgRole.Editor, [
      CatalogActions.Read,
      CatalogConnectionActions.Discover,
      ...(canUpdate ? [CatalogActions.Update] : []),
    ]);
    list.mockResolvedValueOnce([catalogs[0]]);
    discover.mockResolvedValueOnce([]);
    render(<ConnectCodingAgents />);
    expect(await screen.findByText('No models were returned for this catalog.')).toBeVisible();
    const manage = screen.queryByRole('link', { name: 'Manage catalog' });
    if (canUpdate) {
      expect(manage).toHaveAttribute('href', '/nested/grafana/a/grafana-aigateway-app/catalogs/edit/first');
    } else {
      expect(manage).not.toBeInTheDocument();
      expect(screen.getByText('Ask an administrator to add a model to first.')).toBeVisible();
    }
    expectNoSetup();
  });

  test.each([false, true])('gates catalog management for the empty list (can create: %s)', async (canCreate) => {
    signInAs(OrgRole.Editor, [CatalogActions.Read, ...(canCreate ? [CatalogActions.Create] : [])]);
    list.mockResolvedValueOnce([]);
    render(<ConnectCodingAgents />);
    expect(await screen.findByText('No saved model catalogs in this namespace.')).toBeVisible();
    if (canCreate) {
      expect(screen.getByRole('link', { name: 'Manage catalogs' })).toBeVisible();
    } else {
      expect(screen.queryByRole('link', { name: 'Manage catalogs' })).not.toBeInTheDocument();
    }
    expectNoSetup();
  });

  test.each([
    [403, /did not allow you to list model catalogs/],
    [404, /saved catalog API needed here is unavailable/],
  ])('reports catalog list %s without trying another model source', async (status, message) => {
    list.mockRejectedValueOnce(serverError(status));
    render(<ConnectCodingAgents />);
    expect(await screen.findByText(message)).toBeVisible();
    expect(screen.queryByRole('combobox', { name: 'Saved model catalog' })).not.toBeInTheDocument();
    expect(discover).not.toHaveBeenCalled();
    expectNoSetup();
  });
});
