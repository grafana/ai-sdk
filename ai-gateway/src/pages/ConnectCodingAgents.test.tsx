import React from 'react';
import { OrgRole } from '@grafana/data';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { signInAs } from '../testUtils';
import ConnectCodingAgents from './ConnectCodingAgents';

jest.mock('../api/modelCatalogs', () => ({
  discoverCatalogModels: jest.fn(),
  listModelCatalogs: jest.fn(),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appUrl: 'https://grafana.example/nested/grafana/', namespace: 'stacks/test?#' },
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
    onChange: (option: { value: string } | null) => void;
  }) => (
    <select
      id={id}
      value={value ?? ''}
      onChange={(event) => onChange(options.find(({ value }) => value === event.target.value) ?? null)}
    >
      <option value="">Choose an option</option>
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

async function selectCatalog(name: string) {
  const picker = await screen.findByRole('combobox', { name: 'Saved model catalog' });
  await act(async () => {
    fireEvent.change(picker, { target: { value: name } });
  });
}

function serverError(status: number) {
  return { status, data: { message: 'private server details' } };
}

describe('Connect coding agents', () => {
  beforeEach(() => {
    list.mockReset().mockResolvedValue(catalogs);
    discover.mockReset().mockResolvedValue(models);
    signInAs(OrgRole.Editor, [CatalogActions.Read, ...Object.values(CatalogConnectionActions)]);
  });

  test('refuses direct navigation without catalog read, even for an Admin', () => {
    signInAs(OrgRole.Admin, Object.values(CatalogConnectionActions));
    render(<ConnectCodingAgents />);
    expect(screen.getByText("You can't view model catalogs")).toBeInTheDocument();
    expect(list).not.toHaveBeenCalled();
    expect(discover).not.toHaveBeenCalled();
  });

  test('shows the saved catalog list to a Viewer but does not request discovery without its separate action', async () => {
    signInAs(OrgRole.Viewer, [CatalogActions.Read]);
    render(<ConnectCodingAgents />);
    expect(screen.getByRole('region', { name: 'Connection options' })).toBeVisible();
    await selectCatalog('first');
    expect(screen.getByText('You can read catalogs but not discover their models')).toBeInTheDocument();
    expect(discover).not.toHaveBeenCalled();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /copy the url/i })).not.toBeInTheDocument();
  });

  test('describes the two connection options after the shared picker without offering setup controls', async () => {
    render(<ConnectCodingAgents />);
    await selectCatalog('first');
    const model = await screen.findByRole('combobox', { name: 'Model ID or alias' });
    const section = screen.getByRole('region', { name: 'Connection options' });
    expect(model.compareDocumentPosition(section)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    const headings = screen.getAllByRole('heading', { level: 2 });
    expect(headings).toHaveLength(3);
    expect(headings[0]).toHaveAccessibleName('Agents');
    expect(headings[1]).toHaveAccessibleName('Saved catalog');
    expect(headings[2]).toHaveAccessibleName('Connection options');

    const options = within(section);
    expect(options.getByRole('heading', { level: 3, name: 'Gateway only' })).toBeVisible();
    expect(options.getByText('No local tooling required.')).toBeVisible();
    expect(
      options.getByRole('heading', {
        level: 3,
        name: 'Gateway + Agent Observability',
      })
    ).toBeVisible();
    expect(options.getByText('Recommended for richer session insights')).toBeVisible();
    expect(options.getByText(/optional agent-side tooling can capture local tool activity/)).toBeVisible();
    expect(
      options.getByText('Both use the same saved catalog, model settings, and Grafana permissions.')
    ).toBeVisible();
    expect(options.getByText('This page does not enable or configure either option.')).toBeVisible();
    expect(
      section.querySelector('a, button, input, select, textarea, [tabindex], [role="switch"], [role="radio"]')
    ).toBeNull();
    expect(list).toHaveBeenCalledTimes(1);
    expect(discover).toHaveBeenCalledTimes(1);
    expect(discover).toHaveBeenCalledWith('first');
  });

  test('checks profile actions independently, without treating them as terminal rights or setup support', async () => {
    signInAs(OrgRole.Viewer, [
      CatalogActions.Read,
      CatalogConnectionActions.Discover,
      CatalogConnectionActions.Messages,
    ]);
    render(<ConnectCodingAgents />);
    const agents = screen.getByRole('group', { name: 'Coding agents' });
    expect(agents).toBeInTheDocument();
    const claude = screen.getByRole('checkbox', { name: 'Claude Code' });
    const opencode = screen.getByRole('checkbox', { name: 'OpenCode' });
    const pi = screen.getByRole('checkbox', { name: 'Pi' });
    expect(claude).toHaveAccessibleDescription('Messages');
    expect(pi).toHaveAccessibleDescription('Chat Completions');
    fireEvent.click(claude);
    fireEvent.click(opencode);
    expect(claude).toBeChecked();
    expect(opencode).toBeChecked();
    expect(screen.getByText(/Messages setup is not available/)).toBeInTheDocument();
    expect(screen.queryByText(/do not include the catalog Messages action/)).not.toBeInTheDocument();
    expect(screen.getByText(/do not include the catalog Chat Completions action/)).toBeInTheDocument();
    fireEvent.click(opencode);
    fireEvent.click(pi);
    expect(opencode).not.toBeChecked();
    expect(pi).toBeChecked();
    expect(claude).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Codex' })).toBeDisabled();
    expect(screen.getByText(/requires a Responses endpoint on saved catalogs/)).toBeInTheDocument();
    await screen.findByRole('combobox', { name: 'Saved model catalog' });
    expect(discover).not.toHaveBeenCalled();
    expect(screen.getByText(/does not verify provider or key health/)).toBeInTheDocument();
  });

  test('projects only canonical IDs and explicit aliases, preserving the subpath in the saved catalog URL', async () => {
    render(<ConnectCodingAgents />);
    await selectCatalog('first');
    expect(discover).toHaveBeenCalledWith('first');
    const picker = await screen.findByRole('combobox', { name: 'Model ID or alias' });
    expect(screen.getByRole('option', { name: 'balanced (model ID)' })).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'team (alias for balanced)' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /stored-not-discovered|native/i })).not.toBeInTheDocument();
    fireEvent.change(picker, { target: { value: 'team' } });
    expect(picker).toHaveValue('team');
    expect(
      screen.getByText(
        'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks%2Ftest%3F%23/modelcatalogs/first'
      )
    ).toBeInTheDocument();
    expect(discover).toHaveBeenCalledTimes(1);
  });

  test('clears model choice on catalog changes and ignores delayed discovery for a previously selected catalog', async () => {
    let finish!: (value: DiscoveredCatalogModel[]) => void;
    const delayed = new Promise<DiscoveredCatalogModel[]>((resolve) => {
      finish = resolve;
    });
    discover
      .mockResolvedValueOnce(models)
      .mockReturnValueOnce(delayed)
      .mockResolvedValueOnce([{ id: 'new' }]);
    render(<ConnectCodingAgents />);
    await selectCatalog('first');
    const initial = await screen.findByRole('combobox', { name: 'Model ID or alias' });
    fireEvent.change(initial, { target: { value: 'team' } });
    expect(initial).toHaveValue('team');
    await selectCatalog('second');
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Copy the URL of first' })).not.toBeInTheDocument();
    await selectCatalog('first');
    const picker = await screen.findByRole('combobox', { name: 'Model ID or alias' });
    expect(picker).toHaveValue('');
    await act(async () => finish([{ id: 'stale' }]));
    expect(screen.getByRole('option', { name: 'new (model ID)' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /stale|team/ })).not.toBeInTheDocument();
  });

  test.each([
    [403, 'Grafana did not allow you to discover models in this catalog.'],
    [404, /could not find this catalog or its discovery route/],
    [424, /could not use this saved catalog configuration/],
    [501, /saved catalog API needed here is unavailable/],
  ])('reports discovery %s without displaying server details or stale output', async (status, message) => {
    discover.mockRejectedValueOnce(serverError(status));
    render(<ConnectCodingAgents />);
    await selectCatalog('first');
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.queryByText(/private server details/)).not.toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /copy the url/i })).not.toBeInTheDocument();
  });

  test('refresh removes a deleted catalog and does not infer replacements or reset agent choices', async () => {
    list.mockResolvedValueOnce([catalogs[0]]).mockResolvedValueOnce([]);
    discover.mockRejectedValueOnce(serverError(404));
    render(<ConnectCodingAgents />);
    const claude = screen.getByRole('checkbox', { name: 'Claude Code' });
    fireEvent.click(claude);
    await selectCatalog('first');
    await screen.findByText(/could not find this catalog or its discovery route/);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh catalogs' }));
    expect(await screen.findByText('No saved model catalogs in this namespace.')).toBeInTheDocument();
    expect(claude).toBeChecked();
    expect(discover).toHaveBeenCalledTimes(1);
  });

  test('distinguishes an empty discovery response from a denied or unavailable API', async () => {
    discover.mockResolvedValueOnce([]);
    render(<ConnectCodingAgents />);
    await selectCatalog('first');
    expect(await screen.findByText('No models were returned for this catalog.')).toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Model ID or alias' })).not.toBeInTheDocument();
  });

  test.each([
    [403, /did not allow you to list model catalogs/],
    [404, /saved catalog API needed here is unavailable/],
  ])('reports catalog list %s without offering any other catalog source', async (status, message) => {
    list.mockRejectedValueOnce(serverError(status));
    render(<ConnectCodingAgents />);
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Saved model catalog' })).not.toBeInTheDocument();
    expect(discover).not.toHaveBeenCalled();
  });
});
