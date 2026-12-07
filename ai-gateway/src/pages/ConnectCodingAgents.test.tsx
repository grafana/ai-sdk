import React from 'react';
import { OrgRole } from '@grafana/data';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { signInAs } from '../testUtils';
import { CodingAgentSetup } from './CodingAgentSetup';
import ConnectCodingAgents from './ConnectCodingAgents';

jest.mock('../api/modelCatalogs', () => ({ discoverCatalogModels: jest.fn(), listModelCatalogs: jest.fn() }));
jest.mock('./CodingAgentSetup', () => {
  const actual = jest.requireActual('./CodingAgentSetup');
  return {
    ...actual,
    CodingAgentSetup: jest.fn(actual.CodingAgentSetup),
  };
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

async function openOverride() {
  const button = await screen.findByRole('button', { name: 'Override model' });
  await act(async () => {
    fireEvent.click(button);
  });
}

function serverError(status: number) {
  return { status, data: { message: 'private server details' } };
}

function expectNoSetup() {
  expect(setup).not.toHaveBeenCalled();
  expect(screen.queryByRole('button', { name: /copy the url/i })).not.toBeInTheDocument();
  expect(screen.queryByText(/session insights/i)).not.toBeInTheDocument();
}

describe('Connect coding agents', () => {
  beforeEach(() => {
    list.mockReset().mockResolvedValue(catalogs);
    discover.mockReset().mockResolvedValue(models);
    setup.mockClear();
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

  test('Viewer can launch guidance without discovery and sees catalog-specific override access help', async () => {
    signInAs(OrgRole.Viewer, [CatalogActions.Read]);
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    expect(screen.getByRole('button', { name: 'Override model' })).toHaveAttribute('aria-expanded', 'false');
    await openOverride();
    expect(screen.getByText('Model override access needed')).toBeVisible();
    expect(screen.getByText(/permission to read the config for/)).toHaveTextContent('first');
    expect(discover).not.toHaveBeenCalled();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expectNoSetup();
    fireEvent.click(screen.getByRole('button', { name: 'Continue to setup' }));
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ modelSelector: null, hasInvokeAction: false, step: 'launch' });
  });

  test('preselects a sole catalog without discovery or override; the wizard keeps choices between steps', async () => {
    signInAs(OrgRole.Editor, [CatalogActions.Read, CatalogConnectionActions.Messages]);
    list.mockResolvedValueOnce([catalogs[0]]);
    const capture = () => screen.queryByRole('region', { name: 'Agent Observability (optional)' });
    render(<ConnectCodingAgents />);
    expect(screen.getByRole('region', { name: 'Choose agent and catalog' })).toBeVisible();
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(discover).not.toHaveBeenCalled();
    expectNoSetup();
    fireEvent.click(screen.getByRole('button', { name: 'Continue to setup' }));
    expect(setup.mock.calls.at(-1)?.[0]).toEqual({
      agent: 'claude-code',
      catalogName: 'first',
      modelSelector: null,
      catalogURL:
        'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks%2Ftest%3F%23/modelcatalogs/first',
      hasInvokeAction: true,
      step: 'launch',
    });
    expect(screen.getByRole('heading', { name: 'Launch Claude Code' })).toHaveFocus();
    expect(screen.queryByRole('combobox', { name: 'Coding agent' })).not.toBeInTheDocument();
    expect(screen.getByText('2. Launch')).toHaveAttribute('aria-current', 'step');
    expect(capture()).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Check connection' }));
    expect(screen.getByRole('heading', { name: 'Check connection' })).toHaveFocus();
    expect(screen.getByText('3. Check')).toHaveAttribute('aria-current', 'step');
    expect(screen.queryByRole('button', { name: 'Copy Claude Code launch' })).not.toBeInTheDocument();
    const prompt = screen.getByText('Reply with OK only. Do not use tools.');
    const disclosure = screen.getByRole('button', { name: 'See tool calls and timing in Agent Observability' });
    expect(prompt).toBeVisible();
    expect(prompt.compareDocumentPosition(disclosure) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(disclosure);
    expect(screen.getByRole('link', { name: 'Open Agent Observability setup' })).toHaveAttribute(
      'href',
      '/nested/grafana/a/grafana-agento11y-app/setup-coding-agent'
    );
    fireEvent.click(screen.getByText('Already configured'));
    const launch = screen.getByText(/command claude --setting-sources user/);
    expect(launch).toBeVisible();
    expect(launch).not.toHaveTextContent(/ANTHROPIC_(MODEL|DEFAULT_HAIKU_MODEL)/);
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({
      step: 'check',
      catalogName: 'first',
      modelSelector: null,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByRole('heading', { name: 'Launch Claude Code' })).toHaveFocus();
    expect(capture()).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    expect(screen.getByRole('heading', { name: 'Choose agent and catalog' })).toHaveFocus();
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(list).toHaveBeenCalledTimes(1);
    expect(discover).not.toHaveBeenCalled();
  });

  test('multiple candidates require explicit selection; switching guides retains the alias and uses the right action hint', async () => {
    signInAs(OrgRole.Editor, [
      CatalogActions.Read,
      CatalogConnectionActions.Discover,
      CatalogConnectionActions.ChatCompletions,
    ]);
    render(<ConnectCodingAgents />);
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
    expect(discover).not.toHaveBeenCalled();
    await choose('Saved model catalog', 'first');
    await openOverride();
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
    expect(screen.getByRole('option', { name: 'team (alias for balanced)' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /stored-not-discovered|native/ })).not.toBeInTheDocument();
    expectNoSetup();
    await choose('Model ID or alias', 'team');
    await choose('Coding agent', 'pi');
    expect(screen.getByText('Pi setup is not available here yet')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Continue to setup' })).toBeDisabled();
    await choose('Coding agent', 'codex');
    expect(screen.getByText(/requires a Responses endpoint/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Continue to setup' })).toBeDisabled();
    expectNoSetup();
    await choose('Coding agent', 'claude-code');
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('first');
    expect(screen.getByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('team');
    fireEvent.click(screen.getByRole('button', { name: 'Continue to setup' }));
    expect(setup.mock.calls.at(-1)?.[0]).toEqual({
      agent: 'claude-code',
      catalogName: 'first',
      modelSelector: 'team',
      catalogURL:
        'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks%2Ftest%3F%23/modelcatalogs/first',
      hasInvokeAction: false,
      step: 'launch',
    });
    fireEvent.click(screen.getByRole('button', { name: 'Check connection' }));
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ step: 'check', modelSelector: 'team' });
    expect(screen.getByText('Reply with OK only. Do not use tools.')).toBeVisible();
    expect(screen.queryByRole('region', { name: 'Agent Observability (optional)' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    expect(screen.getByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('team');
    fireEvent.click(screen.getByRole('button', { name: 'Use agent defaults' }));
    expect(screen.getByRole('button', { name: 'Override model' })).toHaveFocus();
    expect(screen.getByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
    fireEvent.click(screen.getByRole('button', { name: 'Continue to setup' }));
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ step: 'launch', modelSelector: null });
    expect(discover).toHaveBeenCalledTimes(1);
    expect(list).toHaveBeenCalledTimes(1);
  });

  test('allows launch guidance but not Check when the recipe guard rejects the selection', async () => {
    list.mockResolvedValueOnce([catalogs[0]]);
    discover.mockResolvedValueOnce([{ id: 'sonnet' }]);
    render(<ConnectCodingAgents />);
    await openOverride();
    await choose('Model ID or alias', 'sonnet');
    fireEvent.click(screen.getByRole('button', { name: 'Continue to setup' }));
    expect(screen.getByRole('heading', { name: 'Launch Claude Code' })).toBeVisible();
    expect(screen.getByText('Choose a different model ID or alias')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Check connection' })).toBeDisabled();
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ step: 'launch', modelSelector: 'sonnet' });
  });

  test('catalog changes invalidate previous selections and ignore a superseded response', async () => {
    let finish!: (value: DiscoveredCatalogModel[]) => void;
    const delayed = new Promise<DiscoveredCatalogModel[]>((resolve) => {
      finish = resolve;
    });
    discover.mockResolvedValueOnce(models).mockReturnValueOnce(delayed);
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    await openOverride();
    await choose('Model ID or alias', 'team');
    await choose('Saved model catalog', 'second');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    await openOverride();
    await choose('Saved model catalog', 'first');
    await openOverride();
    await act(async () => finish([{ id: 'stale' }]));
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
    expect(screen.getByRole('option', { name: 'balanced (model ID)' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /stale/ })).not.toBeInTheDocument();
    expect(discover.mock.calls).toEqual([['first'], ['second']]);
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
    await openOverride();
    expect(await screen.findByText(message)).toBeVisible();
    const next = screen.getByRole('button', { name: 'Continue to setup' });
    if (status === 404 || status === 424) {
      expect(next).toBeDisabled();
    } else {
      expect(next).toBeEnabled();
    }
    expect(screen.queryByText(/private server details/)).not.toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expectNoSetup();
    fireEvent.click(screen.getByRole('button', { name: 'Choose another catalog' }));
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveFocus();
    expect(screen.getByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
  });

  test('waits for an open override lookup and remembers an unusable catalog through reselection', async () => {
    let fail!: (error: unknown) => void;
    discover.mockReturnValueOnce(
      new Promise((_, reject) => {
        fail = reject;
      })
    );
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    await openOverride();
    const next = screen.getByRole('button', { name: 'Continue to setup' });
    expect(next).toBeDisabled();
    await act(async () => fail(serverError(424)));
    expect(await screen.findByText(/could not use the saved configuration/)).toBeVisible();
    await choose('Saved model catalog', 'second');
    expect(next).toBeEnabled();
    await choose('Saved model catalog', 'first');
    expect(next).toBeDisabled();
    expect(screen.getByText(/could not use the saved configuration/)).toBeVisible();
    expect(discover.mock.calls).toEqual([['first']]);
    expectNoSetup();
  });

  test('keeps catalog-only setup blocked until an unusable catalog is successfully revalidated', async () => {
    list.mockResolvedValue([catalogs[0]]);
    discover.mockRejectedValueOnce(serverError(424)).mockRejectedValueOnce(serverError(403));
    render(<ConnectCodingAgents />);
    await openOverride();
    await screen.findByText(/could not use the saved configuration/);
    const refresh = screen.getByRole('button', { name: 'Refresh catalogs' });
    fireEvent.click(refresh);
    await screen.findByText(/could not use the saved configuration/);
    expect(screen.getByRole('button', { name: 'Continue to setup' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Override model' })).toBeDisabled();
    fireEvent.click(refresh);
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Continue to setup' })).toBeEnabled();
    expect(discover.mock.calls).toEqual([['first'], ['first'], ['first']]);
  });

  test('closing an optional lookup drops its pending result and permits catalog-only setup', async () => {
    let fail!: (error: unknown) => void;
    discover.mockReturnValueOnce(
      new Promise((_, reject) => {
        fail = reject;
      })
    );
    render(<ConnectCodingAgents />);
    await choose('Saved model catalog', 'first');
    await openOverride();
    const next = screen.getByRole('button', { name: 'Continue to setup' });
    expect(next).toBeDisabled();
    await openOverride();
    await act(async () => fail(serverError(404)));
    expect(next).toBeEnabled();
    fireEvent.click(next);
    expect(setup.mock.calls.at(-1)?.[0]).toMatchObject({ modelSelector: null, catalogName: 'first' });
  });

  test('refresh removes a deleted catalog without resetting the active agent', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce([]);
    render(<ConnectCodingAgents />);
    await screen.findByRole('button', { name: 'Continue to setup' });
    await choose('Coding agent', 'pi');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByText('No saved model catalogs in this namespace.')).toBeVisible();
    expect(screen.getByRole('combobox', { name: 'Coding agent' })).toHaveValue('pi');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
  });

  test('refresh keeps a still-valid catalog and alias even if another catalog appears', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce(catalogs);
    render(<ConnectCodingAgents />);
    await openOverride();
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
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(discover).not.toHaveBeenCalled();
  });

  test('refresh never switches a deleted catalog to its sole replacement', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce([catalogs[1]]);
    render(<ConnectCodingAgents />);
    await openOverride();
    await choose('Model ID or alias', 'team');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByRole('combobox', { name: 'Saved model catalog' })).toHaveValue('');
    expect(screen.queryByTestId('coding-agent-setup-result')).not.toBeInTheDocument();
    expect(discover.mock.calls).toEqual([['first']]);
    await choose('Saved model catalog', 'second');
    expect(discover.mock.calls).toEqual([['first']]);
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    await openOverride();
    expect(await screen.findByRole('combobox', { name: 'Model ID or alias' })).toHaveValue('');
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
      await openOverride();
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
    await openOverride();
    expect(await screen.findByText('No model overrides are listed for this catalog')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Continue to setup' })).toBeEnabled();
    const manage = screen.queryByRole('link', { name: 'Manage catalog' });
    if (canUpdate) {
      expect(manage).toHaveAttribute('href', '/nested/grafana/a/grafana-aigateway-app/catalogs/edit/first');
    } else {
      expect(manage).not.toBeInTheDocument();
      expect(screen.getByText('To choose an override, ask an administrator to add a model to first.')).toBeVisible();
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
