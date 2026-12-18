import React from 'react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { OrgRole } from '@grafana/data';
import { PluginPageProps } from '@grafana/runtime';
import { fireEvent, render, screen } from '@testing-library/react';
import NewCatalog from './NewCatalog';
import { createModelCatalog } from '../api/modelCatalogs';
import { CatalogActions } from '../permissions';
import { signInAs } from '../testUtils';

jest.mock('../api/modelCatalogs', () => ({
  ...jest.requireActual('../api/modelCatalogs'),
  createModelCatalog: jest.fn(),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appUrl: 'https://grafana.example/', namespace: 'stacks-123' },
  PluginPage: ({ children }: PluginPageProps) => <>{children}</>,
}));

const APP = '/a/grafana-aigateway-app';
const URL = 'https://grafana.example/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123/modelcatalogs';
const ALL = Object.values(CatalogActions);

function Arrival() {
  return <div>{useLocation().state?.checkHealthAfterCreate ? 'catalog page after create' : 'catalog page'}</div>;
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={[`${APP}/catalogs/new`]}>
      <Routes>
        <Route path={`${APP}/catalogs/new`} element={<NewCatalog />} />
        <Route path={`${APP}/catalogs/edit/:name`} element={<Arrival />} />
      </Routes>
    </MemoryRouter>
  );
}

function type(element: HTMLElement, value: string) {
  fireEvent.change(element, { target: { value } });
}

describe('pages/NewCatalog', () => {
  beforeEach(() => {
    jest
      .mocked(createModelCatalog)
      .mockReset()
      .mockResolvedValue({} as never);
  });

  test('creates one provider with no models, then opens the catalog for a health check', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();

    expect(screen.queryByText(new RegExp(`^${URL}`))).not.toBeInTheDocument();
    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'ops');
    expect(screen.getByText(`${URL}/ops`)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Connect a provider' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add model' })).not.toBeInTheDocument();
    type(screen.getByLabelText(/^API key/), 'typed-key');
    expect(screen.getByText(/This provider will serve every model/)).toBeInTheDocument();
    expect(createModelCatalog).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));

    expect(await screen.findByText('catalog page after create')).toBeInTheDocument();
    expect(createModelCatalog).toHaveBeenCalledTimes(1);
    expect(createModelCatalog).toHaveBeenCalledWith(
      'ops',
      {
        providers: { anthropic: { type: 'anthropic', serveAllModels: true } },
        models: {},
      },
      { anthropic: { create: 'typed-key' } }
    );
  });

  test('creates Vertex with write-only credential fields and no arrival health request', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();
    const privateKey = '-----BEGIN PRIVATE KEY-----\ncreate-vertex-key\n-----END PRIVATE KEY-----\n';

    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'vertex-team');
    fireEvent.click(screen.getByRole('radio', { name: 'Google Vertex AI' }));
    expect(screen.getByText(/Claude via Anthropic/)).toBeInTheDocument();
    expect(screen.queryByLabelText(/publisher/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Provider endpoint')).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/^API key/)).not.toBeInTheDocument();
    type(screen.getByLabelText('Service-account private key'), 'abandoned-vertex-key');
    fireEvent.click(screen.getByRole('radio', { name: 'Anthropic' }));
    fireEvent.click(screen.getByRole('radio', { name: 'Google Vertex AI' }));
    expect(screen.getByLabelText('Service-account private key')).toHaveValue('');

    type(screen.getByLabelText('Google Cloud project'), 'saved-project');
    type(screen.getByLabelText('Vertex location'), 'us-east5');
    type(screen.getByLabelText('Service-account email'), 'saved@example.invalid');
    type(screen.getByLabelText('Service-account private key'), privateKey);
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));

    expect(await screen.findByText('catalog page')).toBeInTheDocument();
    expect(createModelCatalog).toHaveBeenCalledTimes(1);
    expect(createModelCatalog).toHaveBeenCalledWith(
      'vertex-team',
      {
        providers: { vertex: { type: 'vertex', project: 'saved-project', location: 'us-east5', serveAllModels: true } },
        models: {},
      },
      { vertex: { create: JSON.stringify({ clientEmail: 'saved@example.invalid', privateKey }) } }
    );
  });

  test('creates Bedrock with one masked bundle, listed-only and no automatic health', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();
    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'bedrock-team');
    fireEvent.click(screen.getByRole('radio', { name: 'Amazon Bedrock' }));
    expect(screen.queryByLabelText(/^Provider endpoint/)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/^API key/)).not.toBeInTheDocument();
    type(screen.getByLabelText('AWS source region'), 'us-east-2');
    const key = { accessKeyId: 'dummy-access', secretAccessKey: 'dummy-secret', sessionToken: 'dummy-token' };
    for (const [label, value] of [
      ['AWS access key ID', key.accessKeyId],
      ['AWS secret access key', key.secretAccessKey],
      ['AWS session token (optional)', key.sessionToken],
    ]) {
      const field = screen.getByLabelText(label);
      expect(field).toHaveAttribute('type', 'password');
      type(field, value);
    }
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));
    expect(await screen.findByText('catalog page', { exact: true })).toBeInTheDocument();
    expect(createModelCatalog).toHaveBeenCalledWith(
      'bedrock-team',
      { providers: { bedrock: { type: 'bedrock', region: 'us-east-2', serveAllModels: false } }, models: {} },
      { bedrock: { create: JSON.stringify(key) } }
    );
    expect(screen.queryByLabelText('AWS session token (optional)')).not.toBeInTheDocument();
  });

  test('uses a safe duplicate-name message for a Bedrock create and allows a different name', async () => {
    const rawError = 'private-create-error-sentinel';
    jest.mocked(createModelCatalog).mockRejectedValueOnce({
      status: 409,
      data: { kind: 'Status', message: rawError },
    });
    signInAs(OrgRole.Admin, ALL);
    renderPage();

    const name = screen.getByRole('textbox', { name: /^Catalog name/ });
    type(name, 'taken');
    fireEvent.click(screen.getByRole('radio', { name: 'Amazon Bedrock' }));
    type(screen.getByLabelText('AWS source region'), 'us-east-2');
    type(screen.getByLabelText('AWS access key ID'), 'fake-access-id');
    type(screen.getByLabelText('AWS secret access key'), 'fake-secret-key');
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));

    expect(
      await screen.findByText('A catalog with this name already exists. Choose a different name.')
    ).toBeInTheDocument();
    expect(screen.queryByText(rawError)).not.toBeInTheDocument();
    expect(screen.queryByText(/changed while you were editing/)).not.toBeInTheDocument();
    expect(name).toHaveValue('taken');
    expect(screen.queryByText(/catalog page/)).not.toBeInTheDocument();

    type(name, 'available');
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));
    expect(await screen.findByText('catalog page', { exact: true })).toBeInTheDocument();
    expect(createModelCatalog).toHaveBeenLastCalledWith('available', expect.anything(), {
      bedrock: { create: '{"accessKeyId":"fake-access-id","secretAccessKey":"fake-secret-key"}' },
    });
  });

  test('checks the name as it is typed and shows the URL only for a valid one', () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();

    type(screen.getByRole('textbox', { name: /^Catalog name/ }), '$%^&*');
    expect(screen.getByText("Use only letters, digits and '-', '_', '.' or ':'.")).toBeInTheDocument();
    expect(screen.queryByText(new RegExp(`^${URL}`))).not.toBeInTheDocument();
    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'team');
    expect(screen.getByText(`${URL}/team`)).toBeInTheDocument();
  });

  test('says what is missing without a request', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();

    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));

    expect(await screen.findByText('Enter a name.')).toBeInTheDocument();
    expect(screen.getByText('Enter the API key.')).toBeInTheDocument();
    expect(createModelCatalog).not.toHaveBeenCalled();
  });

  test('requires a custom endpoint for OpenAI-compatible', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();
    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'local');
    fireEvent.click(screen.getByRole('radio', { name: 'OpenAI-compatible' }));
    type(screen.getByLabelText(/^API key/), 'typed-key');
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));
    expect(await screen.findByText('Enter the provider endpoint.')).toBeInTheDocument();
    expect(createModelCatalog).not.toHaveBeenCalled();

    type(screen.getByRole('textbox', { name: /^Provider endpoint/ }), 'https://gateway.example/v1');
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));
    expect(screen.getByText('Enter the API key.')).toBeInTheDocument();
    expect(createModelCatalog).not.toHaveBeenCalled();
    type(screen.getByLabelText(/^API key/), 'typed-key');
    fireEvent.click(await screen.findByRole('button', { name: 'Create catalog' }));
    expect(await screen.findByText('catalog page after create')).toBeInTheDocument();
    expect(createModelCatalog).toHaveBeenCalledWith(
      'local',
      {
        providers: {
          'openai-compatible': {
            type: 'openai-compatible',
            baseURL: 'https://gateway.example/v1',
            serveAllModels: true,
          },
        },
        models: {},
      },
      { 'openai-compatible': { create: 'typed-key' } }
    );
  });

  test('a provider type change clears the key before saving', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage();
    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'ops');
    type(screen.getByLabelText(/^API key/), 'previous-provider-key');
    fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }));
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));
    expect(await screen.findByText('Enter the API key.')).toBeInTheDocument();
    expect(createModelCatalog).not.toHaveBeenCalled();
  });

  test('shows a refused create as returned and keeps the input', async () => {
    const message = 'modelcatalogs.aigateway.ext.grafana.app "ops" already exists';
    jest.mocked(createModelCatalog).mockRejectedValue({ status: 400, data: { kind: 'Status', message } });
    signInAs(OrgRole.Admin, ALL);
    renderPage();

    type(screen.getByRole('textbox', { name: /^Catalog name/ }), 'ops');
    type(screen.getByLabelText(/^API key/), 'typed-key');
    fireEvent.click(screen.getByRole('button', { name: 'Create catalog' }));

    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /^Catalog name/ })).toHaveValue('ops');
    expect(screen.queryByText(/catalog page/)).not.toBeInTheDocument();
  });

  test('offers no catalog creation without the create action', () => {
    signInAs(OrgRole.Editor, [CatalogActions.Read]);
    renderPage();

    expect(screen.getByText("You can't create model catalogs")).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Create catalog' })).not.toBeInTheDocument();
  });

  test('shows nothing without the read action', () => {
    signInAs(OrgRole.Admin, []);
    renderPage();

    expect(screen.getByText("You can't view model catalogs")).toBeInTheDocument();
  });
});
