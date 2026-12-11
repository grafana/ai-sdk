import React from 'react';
import { Link, MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom';
import { OrgRole } from '@grafana/data';
import { PluginPageProps } from '@grafana/runtime';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CatalogPage from './CatalogPage';
import {
  CatalogHealth,
  checkModelCatalogHealth,
  deleteModelCatalog,
  getModelCatalog,
  listProviderModels,
  ProviderModelListing,
  SecureChanges,
  updateModelCatalog,
} from '../api/modelCatalogs';
import { ModelCatalog } from '../generated/modelcatalog/v1alpha1/modelcatalog_object_gen';
import { Spec } from '../generated/modelcatalog/v1alpha1/types.spec.gen';
import { CatalogActions } from '../permissions';
import { signInAs } from '../testUtils';

jest.mock('../api/modelCatalogs', () => ({
  ...jest.requireActual('../api/modelCatalogs'),
  getModelCatalog: jest.fn(),
  checkModelCatalogHealth: jest.fn(),
  listProviderModels: jest.fn(),
  updateModelCatalog: jest.fn(),
  deleteModelCatalog: jest.fn(),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appUrl: 'https://grafana.example/', namespace: 'stacks-123' },
  PluginPage: ({ subTitle, actions, children }: PluginPageProps) => (
    <>
      {subTitle}
      <div role="group" aria-label="Catalog actions">
        {actions}
      </div>
      {children}
    </>
  ),
}));

const APP = '/a/grafana-aigateway-app';
const TYPED_KEY = 'typed-provider-key';
const READ_ONLY = [CatalogActions.Read];
const SUCCESS_BADGES = /^(Key saved|Key accepted|Model listed)$/;
const ALL = Object.values(CatalogActions);

const stored: ModelCatalog = {
  apiVersion: 'aigateway.ext.grafana.app/v1alpha1',
  kind: 'ModelCatalog',
  metadata: { name: 'team', namespace: 'stacks-123', resourceVersion: '7' },
  spec: {
    providers: { anthropic: { type: 'anthropic' }, openai: { type: 'openai' }, spare: { type: 'openai' } },
    models: {
      balanced: {
        name: 'Balanced',
        aliases: ['default'],
        primary: { provider: 'anthropic', model: 'claude-sonnet-4-6' },
        fallback: [{ provider: 'openai', model: 'gpt-5' }],
      },
      'gpt-5': { name: 'gpt-5', primary: { provider: 'openai', model: 'gpt-5' } },
    },
  },
  secure: {
    anthropic: { name: 'inline-anthropic' },
    openai: { name: 'inline-openai' },
    spare: { name: 'inline-spare' },
  },
};

const storedVertex: ModelCatalog = {
  ...stored,
  spec: {
    providers: { studio: { type: 'vertex', project: 'saved-project', location: 'us-east5' } },
    models: {
      balanced: {
        name: 'Balanced',
        primary: { provider: 'studio', publisher: 'anthropic', model: 'claude-sonnet-4-6' },
      },
    },
  },
  secure: { studio: { name: 'inline-studio' } },
};

const listing: CatalogHealth = {
  providers: { anthropic: 'ok', openai: 'invalidKey', spare: 'unreachable' },
  models: { balanced: { primary: 'ok', fallback: ['notChecked'] }, 'gpt-5': { primary: 'notChecked', fallback: [] } },
};

function updated(catalog: ModelCatalog, spec: Spec, secure: SecureChanges): ModelCatalog {
  const names = Object.fromEntries(
    Object.entries(catalog.secure ?? {}).filter(([provider]) => !secure[provider]?.remove)
  );
  for (const [provider, change] of Object.entries(secure)) {
    if (change.create) {
      names[provider] = { name: `inline-${provider}-new` };
    }
  }
  return { ...catalog, metadata: { ...catalog.metadata, resourceVersion: '8' }, spec, secure: names };
}

function BackButton() {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => navigate(-1)}>
      Back
    </button>
  );
}

function renderPage(withNavigation = false, arrival?: 'create' | 'reload') {
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: arrival === 'create' ? `${APP}/catalogs` : `${APP}/catalogs/edit/team`,
          state: arrival === 'reload' ? { checkHealthAfterCreate: true } : null,
        },
      ]}
    >
      {withNavigation && (
        <>
          <Link to={`${APP}/catalogs`}>Catalog list</Link>
          <Link to={`${APP}/catalogs/edit/team`}>Team catalog</Link>
          <Link to={`${APP}/catalogs/edit/team`} state={{ checkHealthAfterCreate: true }}>
            Create arrival
          </Link>
          <BackButton />
        </>
      )}
      <Routes>
        <Route path={`${APP}/catalogs`} element={<div>catalog list</div>} />
        <Route path={`${APP}/catalogs/edit/:name`} element={<CatalogPage />} />
      </Routes>
    </MemoryRouter>
  );
}

async function openPage() {
  renderPage();
  await screen.findByRole('listitem', { name: 'balanced' });
}

function card(provider: string) {
  return within(screen.getByRole('region', { name: provider }));
}

function dialog() {
  return within(screen.getByRole('dialog'));
}

function type(element: HTMLElement, value: string) {
  fireEvent.change(element, { target: { value } });
}

function lastUpdate() {
  const calls = jest.mocked(updateModelCatalog).mock.calls;
  return calls[calls.length - 1];
}

describe('pages/CatalogPage', () => {
  beforeEach(() => {
    jest.mocked(getModelCatalog).mockReset().mockResolvedValue(stored);
    jest.mocked(checkModelCatalogHealth).mockReset().mockResolvedValue(listing);
    jest
      .mocked(listProviderModels)
      .mockReset()
      .mockResolvedValue({ status: 'ok', modelIds: ['claude-listed', 'claude-other'] });
    jest
      .mocked(updateModelCatalog)
      .mockReset()
      .mockImplementation((catalog, spec, secure) => Promise.resolve(updated(catalog, spec, secure)));
    jest.mocked(deleteModelCatalog).mockReset().mockResolvedValue();
  });

  describe('client observability opt-out', () => {
    const name = 'Allow clients to opt out of Gateway observability';

    test('defaults on and keeps explicit false when the writer removes a provider', async () => {
      signInAs(OrgRole.Admin, ALL);
      await openPage();
      const observability = screen.getByRole('region', { name: 'Observability' });
      const providers = screen.getByRole('region', { name: 'Providers' });
      const toggle = within(observability).getByRole('switch', { name });
      expect(observability.compareDocumentPosition(providers)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
      expect(within(providers).queryByRole('switch', { name })).not.toBeInTheDocument();
      expect(toggle).toBeChecked();

      fireEvent.click(toggle);
      await waitFor(() => expect(toggle).not.toBeChecked());
      const disabledSpec = { ...stored.spec, allowClientObservabilityOptOut: false };
      expect(lastUpdate()).toEqual([stored, disabledSpec, {}]);

      fireEvent.click(card('spare').getByRole('button', { name: 'Remove spare' }));
      fireEvent.click(dialog().getByRole('button', { name: 'Remove' }));
      await waitFor(() => expect(screen.queryByRole('region', { name: 'spare' })).not.toBeInTheDocument());
      expect(lastUpdate()[0].spec).toEqual(disabledSpec);
      expect(lastUpdate()[1]).toEqual({
        ...disabledSpec,
        providers: { anthropic: stored.spec.providers.anthropic, openai: stored.spec.providers.openai },
      });
      expect(toggle).not.toBeChecked();

      fireEvent.click(toggle);
      await waitFor(() => expect(toggle).toBeChecked());
      expect(lastUpdate()[1].allowClientObservabilityOptOut).toBe(true);
    });

    test('displays saved false to readers without letting them change it', async () => {
      signInAs(OrgRole.Viewer, READ_ONLY);
      jest.mocked(getModelCatalog).mockResolvedValue({
        ...stored,
        spec: { ...stored.spec, allowClientObservabilityOptOut: false },
      });
      await openPage();
      const observability = screen.getByRole('region', { name: 'Observability' });
      const toggle = within(observability).getByRole('switch', { name });
      expect(toggle).not.toBeChecked();
      expect(toggle).toBeDisabled();
      fireEvent.click(toggle);
      expect(updateModelCatalog).not.toHaveBeenCalled();
    });
  });

  test('edits the Vertex destination without a secret, then replaces the write-only credential', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue(storedVertex);
    await openPage();
    expect(card('studio').getByText('saved-project · us-east5')).toBeInTheDocument();
    fireEvent.click(card('studio').getByRole('button', { name: 'Edit connection' }));
    expect(dialog().queryByLabelText('Service-account private key')).not.toBeInTheDocument();
    type(dialog().getByLabelText('Google Cloud project'), 'changed-project');
    type(dialog().getByLabelText('Vertex location'), 'global');
    fireEvent.click(dialog().getByRole('button', { name: 'Save connection' }));
    await card('studio').findByText('changed-project · global');
    expect(lastUpdate()).toEqual([
      storedVertex,
      {
        ...storedVertex.spec,
        providers: { studio: { type: 'vertex', project: 'changed-project', location: 'global' } },
      },
      {},
    ]);

    fireEvent.click(card('studio').getByRole('button', { name: 'Replace credential' }));
    const privateKey = '-----BEGIN PRIVATE KEY-----\nrotation-sentinel\n-----END PRIVATE KEY-----\n';
    expect(dialog().getByLabelText('Service-account private key')).toHaveValue('');
    expect(dialog().getByLabelText('Service-account email')).toHaveValue('');
    type(dialog().getByLabelText('Service-account email'), 'rotated@example.invalid');
    type(dialog().getByLabelText('Service-account private key'), privateKey);
    fireEvent.click(dialog().getByRole('button', { name: 'Save credential' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(lastUpdate()[0].metadata.resourceVersion).toBe('8');
    expect(lastUpdate()[2]).toEqual({
      studio: { create: JSON.stringify({ clientEmail: 'rotated@example.invalid', privateKey }) },
    });
    expect(screen.queryByText(/rotation-sentinel/)).not.toBeInTheDocument();
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    expect(listProviderModels).not.toHaveBeenCalled();
  });

  test.each([
    { status: 'ok', modelIds: ['claude-opus-4-6'], message: undefined },
    { status: 'partial', modelIds: ['claude-opus-4-6'], message: undefined },
    { status: 'ok', modelIds: [], message: 'No models returned. Enter a model ID manually.' },
    { status: 'partial', modelIds: [], message: 'No suggestions from this listing. Enter a model ID manually.' },
    { status: 'refused', modelIds: [], message: 'Could not list models. Enter a model ID manually.' },
    { status: 'invalidKey', modelIds: [], message: 'Saved credential rejected. Replace it or enter a model ID.' },
  ] satisfies Array<ProviderModelListing & { message?: string }>)(
    'opens live Vertex suggestions once and accepts manual entry for $status with IDs $modelIds',
    async ({ status, modelIds, message }) => {
      signInAs(OrgRole.Admin, ALL);
      jest.mocked(getModelCatalog).mockResolvedValue(storedVertex);
      jest.mocked(listProviderModels).mockResolvedValue({ status, modelIds });
      await openPage();
      const input = card('studio').getByRole('combobox', { name: 'Add a model to studio' });
      expect(card('studio').getByText('Suggestions don’t verify project access.')).toBeVisible();
      expect(input).toHaveAccessibleDescription('Suggestions don’t verify project access.');
      expect(listProviderModels).not.toHaveBeenCalled();
      type(input, 'claude');
      expect(listProviderModels).not.toHaveBeenCalled();
      fireEvent.click(input);
      await waitFor(() => expect(listProviderModels).toHaveBeenCalledWith('team', 'studio'));
      if (message) {
        await card('studio').findByText(message);
        expect(card('studio').getByRole('status')).toHaveTextContent(message);
        fireEvent.keyDown(input, { key: 'Escape' });
      } else {
        await card('studio').findByRole('option', { name: 'claude-opus-4-6' });
        expect(card('studio').queryByRole('status')).not.toBeInTheDocument();
        expect(
          card('studio').queryByText(/Anthropic publisher listing|listing is incomplete/i)
        ).not.toBeInTheDocument();
        expect(card('studio').getAllByRole('option')).toHaveLength(1);
        type(input, 'no-match');
        expect(card('studio').getByRole('status')).toHaveTextContent(
          'No matching models. You can add the ID you typed.'
        );
        type(input, 'opus');
        fireEvent.click(card('studio').getByRole('option', { name: 'claude-opus-4-6' }));
        expect(input).toHaveValue('claude-opus-4-6');
      }
      expect(updateModelCatalog).not.toHaveBeenCalled();
      type(input, 'claude-manual-id@20250301');
      fireEvent.click(card('studio').getByRole('button', { name: 'Add model' }));
      await card('studio').findByRole('listitem', { name: 'claude-manual-id@20250301' });
      expect(lastUpdate()[1].models['claude-manual-id@20250301'].primary).toEqual({
        provider: 'studio',
        publisher: 'anthropic',
        model: 'claude-manual-id@20250301',
      });
      expect(lastUpdate()[2]).toEqual({});
      expect(listProviderModels).toHaveBeenCalledTimes(1);
      expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    }
  );

  test('reopens a pending Vertex list once and discards it after rotation', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue(storedVertex);
    let complete!: (listing: ProviderModelListing) => void;
    jest
      .mocked(listProviderModels)
      .mockReturnValueOnce(
        new Promise((resolve) => {
          complete = resolve;
        })
      )
      .mockResolvedValueOnce({ status: 'ok', modelIds: ['claude-opus-4-6'] });
    await openPage();
    const input = () => card('studio').getByRole('combobox', { name: 'Add a model to studio' });
    fireEvent.click(input());
    fireEvent.keyDown(input(), { key: 'Escape' });
    fireEvent.click(input());
    expect(listProviderModels).toHaveBeenCalledTimes(1);

    fireEvent.click(card('studio').getByRole('button', { name: 'Replace credential' }));
    type(dialog().getByLabelText('Service-account email'), 'rotated@example.invalid');
    type(dialog().getByLabelText('Service-account private key'), 'test-new-secret');
    fireEvent.click(dialog().getByRole('button', { name: 'Save credential' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(listProviderModels).toHaveBeenCalledTimes(1);
    fireEvent.click(input());
    await card('studio').findByRole('option', { name: 'claude-opus-4-6' });
    await act(async () => complete({ status: 'ok', modelIds: ['claude-stale-model'] }));
    expect(card('studio').queryByRole('option', { name: 'claude-stale-model' })).not.toBeInTheDocument();
    expect(listProviderModels).toHaveBeenCalledTimes(2);
  });

  test('selects the publisher separately on a Vertex primary and fallback', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue(storedVertex);
    await openPage();
    fireEvent.click(card('studio').getByRole('button', { name: 'balanced' }));
    expect(dialog().getByRole('combobox', { name: 'Primary publisher' })).toHaveValue('Anthropic (Claude)');
    fireEvent.click(dialog().getByRole('button', { name: 'Another provider model' }));
    const fallbackProvider = dialog().getByRole('combobox', { name: 'Fallback 1 provider' });
    fireEvent.keyDown(fallbackProvider, { key: 'ArrowDown' });
    fireEvent.keyDown(fallbackProvider, { key: 'Enter' });
    const fallbackPublisher = dialog().getByRole('combobox', { name: 'Fallback 1 publisher' });
    expect(fallbackPublisher).toHaveValue('Anthropic (Claude)');
    type(dialog().getByRole('textbox', { name: 'Fallback 1 model' }), 'anthropic/claude-haiku-4-5@20251001');
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));
    expect(dialog().getByText('Enter the model ID without a publisher or path.')).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
    type(dialog().getByRole('textbox', { name: 'Fallback 1 model' }), 'claude-haiku-4-5@20251001');
    fireEvent.click(await dialog().findByRole('button', { name: 'Save model' }));
    await waitFor(() => expect(updateModelCatalog).toHaveBeenCalledTimes(1));
    expect(lastUpdate()[1].models.balanced).toMatchObject({
      primary: { provider: 'studio', publisher: 'anthropic', model: 'claude-sonnet-4-6' },
      fallback: [{ provider: 'studio', publisher: 'anthropic', model: 'claude-haiku-4-5@20251001' }],
    });
    expect(lastUpdate()[2]).toEqual({});
  });

  test('validates Bedrock drawer primary and fallback targets without changing other providers', async () => {
    signInAs(OrgRole.Admin, ALL);
    const vertexTarget = storedVertex.spec.models.balanced.primary;
    const otherTarget = { provider: 'openai', model: 'org/custom-model' };
    const mixed: ModelCatalog = {
      ...stored,
      spec: {
        providers: {
          ...stored.spec.providers,
          ...storedVertex.spec.providers,
          aws: { type: 'bedrock', region: 'us-east-2' },
        },
        models: {
          balanced: {
            ...stored.spec.models.balanced,
            primary: { provider: 'aws', model: 'amazon.nova-lite-v1:0' },
            fallback: [{ provider: 'aws', model: 'us.anthropic.claude-sonnet-4-6' }, vertexTarget, otherTarget],
          },
        },
      },
    };
    jest.mocked(getModelCatalog).mockResolvedValue(mixed);
    await openPage();
    fireEvent.click(card('aws').getByRole('button', { name: 'balanced' }));
    const drawer = dialog();
    const primary = drawer.getByRole('textbox', { name: 'Primary model' });
    const fallback = drawer.getByRole('textbox', { name: 'Fallback 1 model' });
    const vertexModel = drawer.getByRole('textbox', { name: 'Fallback 2 model' });
    const save = drawer.getByRole('button', { name: 'Save model' });
    const message = 'Enter a Bedrock model or inference profile ID or ARN.';

    type(primary, 'org/not-a-bedrock-id');
    type(fallback, 'arn:aws:bedrock:us-east-2:123456789012:provisioned-model/invalid');
    fireEvent.click(save);
    expect(drawer.getAllByText(message)).toHaveLength(2);
    expect(updateModelCatalog).not.toHaveBeenCalled();

    const profileARN = 'arn:aws:bedrock:us-east-2:123456789012:inference-profile/us.anthropic.claude-sonnet-4-6';
    type(primary, 'amazon.nova-lite-v1:0');
    type(fallback, profileARN);
    expect(drawer.queryByText(message)).not.toBeInTheDocument();
    expect(drawer.getByRole('combobox', { name: 'Fallback 2 publisher' })).toHaveValue('Anthropic (Claude)');
    type(vertexModel, 'anthropic/claude-sonnet-4-6');
    fireEvent.click(save);
    expect(drawer.getByText('Enter the model ID without a publisher or path.')).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();

    type(drawer.getByRole('textbox', { name: 'Fallback 2 model' }), vertexTarget.model);
    fireEvent.click(await drawer.findByRole('button', { name: 'Save model' }));
    await waitFor(() => expect(updateModelCatalog).toHaveBeenCalledTimes(1));
    expect(lastUpdate()[1].models.balanced).toMatchObject({
      primary: { provider: 'aws', model: 'amazon.nova-lite-v1:0' },
      fallback: [{ provider: 'aws', model: profileARN }, vertexTarget, otherTarget],
    });
    expect(lastUpdate()[2]).toEqual({});
  });

  test('stores an Anthropic blocklist entry on Vertex without moving the publisher to the connection', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue({
      ...storedVertex,
      spec: {
        ...storedVertex.spec,
        providers: { studio: { ...storedVertex.spec.providers.studio, serveAllModels: true } },
      },
    });
    await openPage();
    expect(card('studio').getByText(/studio\/anthropic\//)).toBeInTheDocument();
    const input = card('studio').getByRole('combobox', { name: 'Add a blocked model ID' });
    const hints = card('studio').getAllByText('Suggestions don’t verify project access.');
    expect(hints).toHaveLength(1);
    expect(hints[0].parentElement).toContainElement(input);
    expect(hints[0].parentElement).not.toContainElement(card('studio').getByRole('button', { name: 'Add blocked ID' }));
    expect(input).toHaveAccessibleDescription('Suggestions don’t verify project access.');
    type(input, 'anthropic/claude-opus-4-7');
    expect(card('studio').getByText('Enter the model ID without a publisher or path.')).toBeInTheDocument();
    expect(input).toHaveAccessibleDescription(
      'Enter the model ID without a publisher or path. Suggestions don’t verify project access.'
    );
    expect(card('studio').getByRole('button', { name: 'Add blocked ID' })).toBeDisabled();
    type(input, 'claude-opus-4-7');
    fireEvent.click(card('studio').getByRole('button', { name: 'Add blocked ID' }));
    await card('studio').findByText('anthropic/claude-opus-4-7');
    expect(lastUpdate()[1].providers.studio).toEqual({
      ...storedVertex.spec.providers.studio,
      serveAllModels: true,
      modelBlocklist: ['anthropic/claude-opus-4-7'],
    });
    expect(lastUpdate()[2]).toEqual({});
    expect(listProviderModels).not.toHaveBeenCalled();
  });

  test('does not probe Vertex on arrival; explicit health shows listing-only success', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue(storedVertex);
    jest.mocked(checkModelCatalogHealth).mockResolvedValue({
      providers: { studio: 'ok' },
      models: { balanced: { primary: 'notChecked', fallback: [] } },
    });
    renderPage(true, 'create');
    fireEvent.click(screen.getByRole('link', { name: 'Create arrival' }));
    await screen.findByRole('listitem', { name: 'balanced' });
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    expect(await screen.findByText('Publisher listing read · Project access not checked')).toBeInTheDocument();
    expect(screen.getByText('Model access not checked')).toBeInTheDocument();
    expect(screen.getByText('1 not checked')).toBeInTheDocument();
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);
  });

  test('shows Bedrock partial evidence and rotates the complete write-only bundle', async () => {
    signInAs(OrgRole.Admin, ALL);
    const bedrock = {
      ...stored,
      spec: {
        providers: { aws: { type: 'bedrock', region: 'us-east-2' } },
        models: { balanced: { name: 'Balanced', primary: { provider: 'aws', model: 'existing-profile' } } },
      },
      secure: { aws: { name: 'opaque-stored-reference' } },
    };
    jest.mocked(getModelCatalog).mockResolvedValue(bedrock);
    jest.mocked(checkModelCatalogHealth).mockResolvedValue({
      providers: { aws: 'partial' },
      models: { balanced: { primary: 'ok', fallback: [] } },
    });
    jest.mocked(listProviderModels).mockResolvedValue({
      status: 'partial',
      modelIds: ['amazon.nova-lite-v1:0'],
    });
    await openPage();
    const provider = card('aws');
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    expect(await provider.findByText('Listing incomplete')).toBeInTheDocument();
    expect(provider.getByText('Listed', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    const picker = provider.getByRole('combobox', { name: 'Add a model to aws' });
    fireEvent.click(picker);
    expect(await provider.findByText(/Bedrock listing is incomplete/)).toBeInTheDocument();
    expect(provider.getByRole('option', { name: 'amazon.nova-lite-v1:0' })).toBeInTheDocument();
    type(picker, 'manual-profile');
    fireEvent.click(provider.getByRole('button', { name: 'Add model' }));
    expect(await provider.findByRole('listitem', { name: 'manual-profile' })).toBeInTheDocument();
    expect(lastUpdate()[2]).toEqual({});

    fireEvent.click(provider.getByRole('button', { name: 'Rotate credential' }));
    expect(dialog().getByLabelText('AWS access key ID')).toHaveValue('');
    expect(dialog().getByLabelText('AWS session token (optional)')).toHaveValue('');
    type(dialog().getByLabelText('AWS access key ID'), 'new-fake-access');
    type(dialog().getByLabelText('AWS secret access key'), 'new-fake-secret');
    jest.mocked(updateModelCatalog).mockRejectedValueOnce({
      status: 409,
      data: { kind: 'Status', message: 'private-edit-error-sentinel' },
    });
    fireEvent.click(dialog().getByRole('button', { name: 'Rotate credential' }));
    expect(
      await dialog().findByText('The catalog changed while you were editing it. Reload and try again.')
    ).toBeInTheDocument();
    expect(screen.queryByText('private-edit-error-sentinel')).not.toBeInTheDocument();

    jest.mocked(updateModelCatalog).mockRejectedValueOnce(new Error('private-response-sentinel'));
    fireEvent.click(dialog().getByRole('button', { name: 'Rotate credential' }));
    expect(await dialog().findByText(/Could not save the Bedrock credential/)).toBeInTheDocument();
    expect(screen.queryByText('private-response-sentinel')).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Rotate credential' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(lastUpdate()[2]).toEqual({
      aws: { create: '{"accessKeyId":"new-fake-access","secretAccessKey":"new-fake-secret"}' },
    });
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/opaque-stored-reference|new-fake-access|new-fake-secret/)).not.toBeInTheDocument();
  });

  test.each([true, false])('retains a saved compatible token setting of %s on ordinary edits', async (setting) => {
    signInAs(OrgRole.Admin, ALL);
    const compatible = {
      type: 'openai-compatible',
      baseURL: 'https://llm.example.com/v1',
      useMaxCompletionTokens: setting,
    };
    const mixed: ModelCatalog = {
      ...stored,
      spec: {
        ...stored.spec,
        providers: { ...stored.spec.providers, local: compatible, aws: { type: 'bedrock', region: 'us-east-2' } },
      },
      secure: {
        ...stored.secure,
        local: { name: 'opaque-local-reference' },
        aws: { name: 'opaque-bedrock-reference' },
      },
    };
    jest.mocked(getModelCatalog).mockResolvedValue(mixed);
    await openPage();

    const aws = card('aws');
    type(aws.getByRole('combobox', { name: 'Add a model to aws' }), 'manual-profile');
    fireEvent.click(aws.getByRole('button', { name: 'Add model' }));
    expect(await aws.findByRole('listitem', { name: 'manual-profile' })).toBeInTheDocument();
    expect(lastUpdate()[1].providers.local).toEqual(compatible);
    expect(lastUpdate()[2]).toEqual({});

    const local = card('local');
    const toggle = local.getByRole('switch', { name: 'Serve every model' });
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle).toBeChecked());
    expect(lastUpdate()[1].providers.local).toEqual({ ...compatible, serveAllModels: true });
    expect(lastUpdate()[2]).toEqual({});
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    expect(screen.queryByText(/opaque-(local|bedrock)-reference/)).not.toBeInTheDocument();
  });

  test('adds blocked IDs only in serve-every mode and keeps them removable while disabled', async () => {
    signInAs(OrgRole.Viewer, ALL);
    await openPage();
    const provider = card('spare');
    const toggle = provider.getByRole('switch', { name: 'Serve every model' });
    const addModel = () => provider.queryByRole('combobox', { name: 'Add a model to spare' });
    const blockedIDs = () => within(provider.getByRole('list', { name: 'Blocked model IDs' }));
    const specWith = (serveAllModels: boolean, modelBlocklist?: string[]) => ({
      ...stored.spec,
      providers: {
        ...stored.spec.providers,
        spare: { type: 'openai', serveAllModels, ...(modelBlocklist ? { modelBlocklist } : {}) },
      },
    });
    const expectListedOnly = () => {
      expect(addModel()).toBeInTheDocument();
      expect(provider.queryByRole('button', { name: 'Edit blocked IDs' })).not.toBeInTheDocument();
      expect(provider.queryByRole('combobox', { name: 'Add a blocked model ID' })).not.toBeInTheDocument();
      expect(provider.queryByRole('button', { name: 'Add blocked ID' })).not.toBeInTheDocument();
    };
    expect(toggle).not.toBeChecked();
    expectListedOnly();
    expect(provider.queryByRole('list', { name: 'Blocked model IDs' })).not.toBeInTheDocument();

    fireEvent.click(toggle);
    const field = await provider.findByRole('combobox', { name: 'Add a blocked model ID' });
    const enabled = specWith(true);
    expect(lastUpdate()).toEqual([stored, enabled, {}]);
    expect(addModel()).not.toBeInTheDocument();
    expect(listProviderModels).not.toHaveBeenCalled();
    fireEvent.click(field);
    fireEvent.click(await provider.findByRole('option', { name: 'claude-listed' }));
    expect(listProviderModels).toHaveBeenCalledWith('team', 'spare');
    expect(updateModelCatalog).toHaveBeenCalledTimes(1);
    fireEvent.click(provider.getByRole('button', { name: 'Add blocked ID' }));
    expect(await provider.findByRole('list', { name: 'Blocked model IDs' })).toHaveTextContent('claude-listed');
    const blockedField = provider.getByRole('combobox', { name: 'Add a blocked model ID' });
    type(blockedField, 'claude-listed');
    expect(blockedField).toHaveAccessibleDescription('This ID is already blocked.');
    expect(provider.queryByText('Suggestions don’t verify project access.')).not.toBeInTheDocument();
    const blocked = specWith(true, ['claude-listed']);
    expect(lastUpdate()).toEqual([updated(stored, enabled, {}), blocked, {}]);

    fireEvent.click(toggle);
    await waitFor(expectListedOnly);
    const disabled = specWith(false, ['claude-listed']);
    expect(lastUpdate()).toEqual([updated(stored, blocked, {}), disabled, {}]);

    expect(blockedIDs().getByText('claude-listed')).toBeInTheDocument();
    expect(provider.getByText(/These IDs still cannot be added as listed models/)).toBeInTheDocument();
    fireEvent.click(provider.getByRole('button', { name: 'Remove blocked ID claude-listed' }));
    await waitFor(() => expect(provider.queryByRole('list', { name: 'Blocked model IDs' })).not.toBeInTheDocument());
    expect(lastUpdate()).toEqual([updated(stored, disabled, {}), specWith(false, []), {}]);
    expect(toggle).not.toBeChecked();
    expectListedOnly();
    expect(updateModelCatalog).toHaveBeenCalledTimes(4);
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    expect(listProviderModels).toHaveBeenCalledTimes(2);
  });

  test('enables an empty blocklist in one click and reflects only the saved mode', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    const provider = card('anthropic');
    const toggle = provider.getByRole('switch', { name: 'Serve every model' });
    fireEvent.click(toggle);
    expect(toggle).not.toBeChecked();
    expect(toggle).toBeDisabled();
    await waitFor(() => expect(toggle).toBeChecked());
    expect(updateModelCatalog).toHaveBeenCalledTimes(1);
    expect(lastUpdate()).toEqual([
      stored,
      {
        ...stored.spec,
        providers: { ...stored.spec.providers, anthropic: { type: 'anthropic', serveAllModels: true } },
      },
      {},
    ]);
    expect(provider.getByRole('button', { name: 'balanced' })).toBeInTheDocument();
    expect(provider.queryByRole('button', { name: 'Add model' })).not.toBeInTheDocument();
    expect(listProviderModels).not.toHaveBeenCalled();
  });

  test('keeps the previous mode when a toggle is refused', async () => {
    jest.mocked(updateModelCatalog).mockRejectedValue({ status: 409, data: { message: 'Serving settings refused' } });
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    const provider = card('anthropic');
    const toggle = provider.getByRole('switch', { name: 'Serve every model' });
    fireEvent.click(toggle);
    expect(await provider.findByText('Serving settings refused')).toBeInTheDocument();
    expect(toggle).not.toBeChecked();
    expect(toggle).toBeEnabled();
    expect(provider.getByRole('combobox', { name: 'Add a model to anthropic' })).toBeInTheDocument();
  });

  test.each([400, 409])('keeps the typed blocked ID after a %s refusal', async (status) => {
    jest.mocked(getModelCatalog).mockResolvedValue({
      ...stored,
      spec: {
        ...stored.spec,
        providers: { ...stored.spec.providers, anthropic: { type: 'anthropic', serveAllModels: true } },
      },
    });
    jest.mocked(updateModelCatalog).mockRejectedValue({ status, data: { message: 'Serving settings refused' } });
    signInAs(
      OrgRole.Admin,
      ALL.filter((action) => action !== CatalogActions.ListProviderModels)
    );
    await openPage();
    const provider = card('anthropic');
    const field = provider.getByRole('textbox', { name: 'Add a blocked model ID' });
    type(field, 'claude-sonnet-4-6');
    fireEvent.click(provider.getByRole('button', { name: 'Add blocked ID' }));
    expect(await provider.findByText('Serving settings refused')).toBeInTheDocument();
    expect(field).toHaveValue('claude-sonnet-4-6');
    expect(provider.getByRole('switch', { name: 'Serve every model' })).toBeChecked();
    expect(provider.queryByRole('list', { name: 'Blocked model IDs' })).not.toBeInTheDocument();
    expect(listProviderModels).not.toHaveBeenCalled();
  });

  test.each([true, false])('shows saved settings read-only with unlisted serving %s', async (serveAllModels) => {
    jest.mocked(getModelCatalog).mockResolvedValue({
      ...stored,
      spec: {
        ...stored.spec,
        providers: {
          ...stored.spec.providers,
          spare: { type: 'openai', serveAllModels, modelBlocklist: ['org/blocked'] },
        },
      },
    });
    signInAs(OrgRole.Admin, READ_ONLY);
    await openPage();
    const provider = card('spare');
    expect(
      provider.getByText(serveAllModels ? 'Serves unlisted models' : 'Serves listed models only')
    ).toBeInTheDocument();
    expect(provider.queryByRole('button', { name: 'Remove blocked ID org/blocked' })).not.toBeInTheDocument();
    expect(provider.getByText('Blocked model IDs: org/blocked')).toBeInTheDocument();
    expect(provider.queryByRole('switch')).not.toBeInTheDocument();
    expect(provider.queryByRole('combobox', { name: 'Add a blocked model ID' })).not.toBeInTheDocument();
    expect(provider.queryByRole('textbox', { name: 'Add a blocked model ID' })).not.toBeInTheDocument();
    expect(provider.queryByRole('button', { name: 'Edit blocked IDs' })).not.toBeInTheDocument();
  });

  test('uses the model ID field to fetch, search and choose, with Add model as the only write', async () => {
    signInAs(OrgRole.Viewer, ALL);
    await openPage();
    const provider = card('anthropic');
    const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
    fireEvent.focus(field);
    expect(field).toHaveAttribute('aria-expanded', 'false');
    expect(listProviderModels).not.toHaveBeenCalled();

    fireEvent.click(field);
    await provider.findByRole('option', { name: 'claude-listed' });
    expect(listProviderModels).toHaveBeenCalledWith('team', 'anthropic');
    type(field, 'listed');
    expect(provider.queryByRole('option', { name: 'claude-other' })).not.toBeInTheDocument();
    fireEvent.keyDown(field, { key: 'ArrowDown' });
    expect(field).toHaveAttribute('aria-activedescendant', provider.getByRole('option', { name: 'claude-listed' }).id);
    expect(fireEvent.keyDown(field, { key: 'Enter' })).toBe(false);
    expect(field).toHaveValue('claude-listed');
    expect(field).toHaveAttribute('aria-expanded', 'false');
    expect(listProviderModels).toHaveBeenCalledTimes(1);
    expect(updateModelCatalog).not.toHaveBeenCalled();
    fireEvent.click(provider.getByRole('button', { name: 'Add model' }));
    await provider.findByRole('listitem', { name: 'claude-listed' });
    expect(lastUpdate()[1].models['claude-listed']?.primary).toEqual({ provider: 'anthropic', model: 'claude-listed' });
  });

  test.each(['Tab', 'Escape'])('%s closes suggestions without replacing the typed ID', async (key) => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    const provider = card('anthropic');
    const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
    type(field, 'claude');
    await provider.findByRole('option', { name: 'claude-listed' });
    fireEvent.keyDown(field, { key: 'ArrowDown' });
    expect(field).toHaveAttribute('aria-activedescendant', provider.getByRole('option', { name: 'claude-listed' }).id);
    fireEvent.keyDown(field, { key });
    if (key === 'Tab') {
      fireEvent.blur(field, { relatedTarget: provider.getByRole('button', { name: 'Add model' }) });
    }
    expect(field).toHaveValue('claude');
    expect(field).toHaveAttribute('aria-expanded', 'false');
    expect(updateModelCatalog).not.toHaveBeenCalled();
  });

  test.each([
    [CatalogActions.Read, CatalogActions.Update],
    [CatalogActions.Read, CatalogActions.ListProviderModels],
  ])('does not offer listings with only %s and %s', async (read, action) => {
    signInAs(OrgRole.Admin, [read, action]);
    await openPage();
    expect(screen.queryByRole('combobox', { name: 'Add a model to anthropic' })).not.toBeInTheDocument();
    expect(listProviderModels).not.toHaveBeenCalled();
  });

  test.each([
    [{ status: 'ok', modelIds: [] }, 'The provider returned no models.'],
    [{ status: 'ok', modelIds: ['claude-listed'] }, 'No matching models.'],
    [{ status: 'partial', modelIds: ['claude-listed'] }, 'The provider listing is incomplete.'],
    [{ status: 'invalidKey', modelIds: [] }, 'The provider rejected the saved key.'],
    [undefined, 'Could not list models.'],
  ] satisfies Array<[ProviderModelListing | undefined, string]>)(
    'can add a custom ID with listing %j',
    async (result, message) => {
      signInAs(OrgRole.Admin, ALL);
      if (result) {
        jest.mocked(listProviderModels).mockResolvedValueOnce(result);
      } else {
        jest.mocked(listProviderModels).mockRejectedValueOnce(new Error('raw-provider-error-sentinel'));
      }
      await openPage();
      const provider = card('anthropic');
      const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
      type(field, 'claude-custom');
      expect(provider.getByRole('status')).toHaveTextContent('Loading provider models…');
      await provider.findByText(message, { exact: false });
      expect(screen.queryByText('raw-provider-error-sentinel')).not.toBeInTheDocument();
      expect(field).toHaveValue('claude-custom');
      fireEvent.click(provider.getByRole('button', { name: 'Add model' }));
      await provider.findByRole('listitem', { name: 'claude-custom' });
    }
  );

  test('reopens a pending listing without another request and fetches again after it settles', async () => {
    signInAs(OrgRole.Admin, ALL);
    let resolve!: (value: ProviderModelListing) => void;
    jest.mocked(listProviderModels).mockReturnValueOnce(
      new Promise((finish) => {
        resolve = finish;
      })
    );
    await openPage();
    const provider = card('anthropic');
    const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
    fireEvent.click(field);
    fireEvent.keyDown(field, { key: 'Escape' });
    fireEvent.click(field);
    expect(provider.getByRole('status')).toHaveTextContent('Loading provider models…');
    expect(listProviderModels).toHaveBeenCalledTimes(1);
    await act(() => resolve({ status: 'ok', modelIds: ['reused-model'] }));
    expect(provider.getByRole('option', { name: 'reused-model' })).toBeInTheDocument();

    fireEvent.keyDown(field, { key: 'Escape' });
    fireEvent.click(field);
    expect(await provider.findByRole('option', { name: 'claude-listed' })).toBeInTheDocument();
    expect(listProviderModels).toHaveBeenCalledTimes(2);
  });

  test('does not reuse a pending listing after replacing the key', async () => {
    signInAs(OrgRole.Admin, ALL);
    let resolve!: (value: ProviderModelListing) => void;
    const pending = new Promise<ProviderModelListing>((finish) => {
      resolve = finish;
    });
    jest.mocked(listProviderModels).mockReturnValueOnce(pending);
    await openPage();
    const provider = card('anthropic');
    const fieldName = { name: 'Add a model to anthropic' };
    fireEvent.click(provider.getByRole('combobox', fieldName));
    fireEvent.click(provider.getByRole('button', { name: 'Replace key' }));
    type(dialog().getByLabelText(/^New API key/), TYPED_KEY);
    fireEvent.click(dialog().getByRole('button', { name: 'Save key' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    fireEvent.click(provider.getByRole('combobox', fieldName));
    expect(await provider.findByRole('option', { name: 'claude-listed' })).toBeInTheDocument();
    expect(listProviderModels).toHaveBeenCalledTimes(2);
    await act(() => resolve({ status: 'ok', modelIds: ['old-key-model'] }));
    expect(provider.queryByRole('option', { name: 'old-key-model' })).not.toBeInTheDocument();
  });

  test('does not reuse a pending listing after changing the serving mode', async () => {
    signInAs(OrgRole.Admin, ALL);
    let resolve!: (value: ProviderModelListing) => void;
    jest.mocked(listProviderModels).mockReturnValueOnce(
      new Promise((finish) => {
        resolve = finish;
      })
    );
    await openPage();
    const provider = card('anthropic');
    fireEvent.click(provider.getByRole('combobox', { name: 'Add a model to anthropic' }));
    const toggle = provider.getByRole('switch', { name: 'Serve every model' });
    fireEvent.click(toggle);
    const blockedID = await provider.findByRole('combobox', { name: 'Add a blocked model ID' });
    fireEvent.click(blockedID);
    expect(await provider.findByRole('option', { name: 'claude-listed' })).toBeInTheDocument();
    expect(listProviderModels).toHaveBeenCalledTimes(2);
    await act(() => resolve({ status: 'ok', modelIds: ['old-listing-model'] }));
    expect(provider.queryByRole('option', { name: 'old-listing-model' })).not.toBeInTheDocument();
  });

  test('shows the busy message for both listing and health 429s', async () => {
    signInAs(OrgRole.Admin, ALL);
    const busy = { status: 429, data: { message: 'untrusted-busy-detail' } };
    jest.mocked(listProviderModels).mockRejectedValueOnce(busy);
    jest.mocked(checkModelCatalogHealth).mockRejectedValueOnce(busy);
    await openPage();
    const provider = card('anthropic');
    fireEvent.click(provider.getByRole('combobox', { name: 'Add a model to anthropic' }));
    const message = 'Another check is running for this catalog. Try again in a moment.';
    expect(await provider.findByText(message)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    const alert = await screen.findByText('Catalog health check failed');
    expect(alert.closest('[role="alert"]')).toHaveTextContent(message);
    expect(document.body).not.toHaveTextContent('untrusted-busy-detail');
  });

  test.each(['escape', 'save', 'navigate'])('ignores a listing that finishes after %s', async (action) => {
    signInAs(OrgRole.Admin, ALL);
    let resolve!: (value: ProviderModelListing) => void;
    jest.mocked(listProviderModels).mockReturnValueOnce(
      new Promise((finish) => {
        resolve = finish;
      })
    );
    renderPage(true);
    await screen.findByRole('listitem', { name: 'balanced' });
    const provider = card('anthropic');
    const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
    type(field, 'claude-custom');
    expect(provider.getByRole('status')).toHaveTextContent('Loading provider models…');
    switch (action) {
      case 'escape':
        fireEvent.keyDown(field, { key: 'Escape' });
        break;
      case 'save':
        fireEvent.click(provider.getByRole('button', { name: 'Add model' }));
        await provider.findByRole('listitem', { name: 'claude-custom' });
        break;
      case 'navigate':
        fireEvent.click(screen.getByRole('link', { name: 'Catalog list' }));
        fireEvent.click(screen.getByRole('link', { name: 'Team catalog' }));
        await screen.findByRole('listitem', { name: 'balanced' });
        break;
    }
    await act(() => resolve({ status: 'ok', modelIds: ['claude-custom-stale'] }));
    expect(card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' })).toHaveAttribute(
      'aria-expanded',
      'false'
    );
    expect(screen.queryByRole('option', { name: 'claude-custom-stale' })).not.toBeInTheDocument();
  });

  test('checks health once on create arrival and offers browsing before the first model', async () => {
    jest.mocked(getModelCatalog).mockResolvedValue({ ...stored, spec: { ...stored.spec, models: {} } });
    jest.mocked(checkModelCatalogHealth).mockResolvedValue({
      providers: { anthropic: 'ok', openai: 'ok', spare: 'ok' },
      models: {},
    });
    signInAs(OrgRole.Admin, ALL);
    renderPage(true, 'create');
    fireEvent.click(screen.getByRole('link', { name: 'Create arrival' }));

    const provider = within(await screen.findByRole('region', { name: 'anthropic' }));
    expect(await screen.findByText('No problems found')).toBeInTheDocument();
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);
    expect(checkModelCatalogHealth).toHaveBeenCalledWith('team');
    expect(provider.queryByText(SUCCESS_BADGES)).not.toBeInTheDocument();
    const field = provider.getByRole('combobox', { name: 'Add a model to anthropic' });
    fireEvent.focus(field);
    expect(listProviderModels).not.toHaveBeenCalled();
    fireEvent.click(field);
    expect(await provider.findByRole('option', { name: 'claude-listed' })).toBeInTheDocument();
    expect(listProviderModels).toHaveBeenCalledWith('team', 'anthropic');

    fireEvent.click(screen.getByRole('link', { name: 'Catalog list' }));
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    await screen.findByRole('region', { name: 'anthropic' });
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
  });

  test('does not run arrival health without its permission', async () => {
    signInAs(
      OrgRole.Admin,
      ALL.filter((action) => action !== CatalogActions.CheckHealth)
    );
    renderPage(true, 'create');
    fireEvent.click(screen.getByRole('link', { name: 'Create arrival' }));
    await screen.findByRole('listitem', { name: 'balanced' });
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Check health' })).not.toBeInTheDocument();
  });

  test('does not run arrival health from a refreshed history entry', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage(false, 'reload');
    await screen.findByRole('listitem', { name: 'balanced' });
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
  });

  test('does not replay a create arrival left before the catalog loaded', async () => {
    signInAs(OrgRole.Admin, ALL);
    let finish!: (catalog: ModelCatalog) => void;
    jest.mocked(getModelCatalog).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      })
    );
    renderPage(true, 'create');
    fireEvent.click(screen.getByRole('link', { name: 'Create arrival' }));
    expect(getModelCatalog).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('link', { name: 'Catalog list' }));
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    await screen.findByRole('listitem', { name: 'balanced' });
    await act(() => finish(stored));
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
  });

  test('no health action is offered for an invalid catalog missing providers', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue({ ...stored, spec: { providers: {}, models: {} } });
    renderPage(true, 'create');
    fireEvent.click(screen.getByRole('link', { name: 'Create arrival' }));
    await screen.findByRole('button', { name: 'Connect a provider' });
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Check health' })).not.toBeInTheDocument();
  });

  test('connecting another provider does not reuse a key after switching types', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    fireEvent.click(screen.getByRole('button', { name: 'Connect a provider' }));
    fireEvent.click(dialog().getByRole('radio', { name: 'Anthropic' }));
    type(dialog().getByLabelText(/^API key/), TYPED_KEY);
    fireEvent.click(dialog().getByRole('radio', { name: 'OpenAI' }));
    fireEvent.click(dialog().getByRole('button', { name: 'Connect' }));
    expect(await dialog().findByText('Enter the API key.')).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
  });

  test('checks only on request and shows badges only for listing problems', async () => {
    signInAs(OrgRole.Viewer, [...READ_ONLY, CatalogActions.CheckHealth]);
    await openPage();
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    expect(screen.getByRole('button', { name: 'Checking health…' })).toHaveAttribute('aria-disabled', 'true');
    expect(await card('openai').findByText('Key rejected')).toBeInTheDocument();
    expect(checkModelCatalogHealth).toHaveBeenCalledWith('team');
    expect(card('spare').getByText('Provider unreachable')).toBeInTheDocument();
    expect(card('openai').getByText('Not checked')).toBeInTheDocument();
    expect(within(screen.getByRole('region', { name: 'Providers' })).getByRole('status')).toHaveTextContent(
      '4 problems'
    );
    expect(screen.queryByText(SUCCESS_BADGES)).not.toBeInTheDocument();
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    expect(dialog().getByText('Not checked')).toBeInTheDocument();
  });

  test('ignores a repeated click and shows the first check result', async () => {
    signInAs(OrgRole.Admin, ALL);
    let finish!: (result: CatalogHealth) => void;
    const pending = new Promise<CatalogHealth>((resolve) => {
      finish = resolve;
    });
    jest.mocked(checkModelCatalogHealth).mockReturnValue(pending);
    await openPage();

    const check = screen.getByRole('button', { name: 'Check health' });
    act(() => {
      fireEvent.click(check);
      fireEvent.click(check);
    });
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);

    await act(async () => finish(listing));
    expect(card('openai').getByText('Key rejected')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Check health' })).toBeEnabled();
  });

  test('shows one quiet confirmation when all providers and targets pass', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(checkModelCatalogHealth).mockResolvedValueOnce({
      providers: { anthropic: 'ok', openai: 'ok', spare: 'ok' },
      models: { balanced: { primary: 'ok', fallback: ['ok'] }, 'gpt-5': { primary: 'ok', fallback: [] } },
    });
    await openPage();
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    const providers = within(screen.getByRole('region', { name: 'Providers' }));
    expect(await providers.findByText('No problems found')).toBeInTheDocument();
    expect(providers.getByRole('status')).toHaveTextContent('No problems found');
    expect(screen.queryByText(SUCCESS_BADGES)).not.toBeInTheDocument();
    const actions = within(screen.getByRole('group', { name: 'Catalog actions' }));
    expect(actions.queryByRole('status')).not.toBeInTheDocument();
    expect(actions.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'Check health',
      'Delete catalog',
    ]);
    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    expect(dialog().queryByText(SUCCESS_BADGES)).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Close' }));

    jest.mocked(checkModelCatalogHealth).mockReturnValueOnce(new Promise(() => {}));
    fireEvent.click(actions.getByRole('button', { name: 'Check health' }));
    expect(providers.getByRole('status')).toBeEmptyDOMElement();
  });

  test('a writer without the explicit health permission cannot check', async () => {
    signInAs(
      OrgRole.Admin,
      ALL.filter((action) => action !== CatalogActions.CheckHealth)
    );
    await openPage();
    expect(screen.queryByRole('button', { name: 'Check health' })).not.toBeInTheDocument();
    expect(checkModelCatalogHealth).not.toHaveBeenCalled();
  });

  test('ignores a pending check after a successful edit', async () => {
    signInAs(OrgRole.Admin, ALL);
    let finish!: (result: CatalogHealth) => void;
    const pending = new Promise<CatalogHealth>((resolve) => {
      finish = resolve;
    });
    jest.mocked(checkModelCatalogHealth).mockReturnValueOnce(pending);
    await openPage();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    type(dialog().getByRole('textbox', { name: /^Display name/ }), 'Edited');
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));
    expect(await card('anthropic').findByText('Edited')).toBeInTheDocument();
    await act(async () => finish(listing));
    expect(card('openai').queryByText('Key rejected')).not.toBeInTheDocument();
    expect(within(screen.getByRole('region', { name: 'Providers' })).getByRole('status')).toBeEmptyDOMElement();
    expect(screen.getByRole('button', { name: 'Check health' })).toBeEnabled();
  });

  test('ignores a pending health result after leaving and reopening the catalog', async () => {
    signInAs(OrgRole.Admin, ALL);
    renderPage(true);
    const first = await screen.findByRole('button', { name: 'Check health' });
    let finish!: (result: CatalogHealth) => void;
    jest.mocked(checkModelCatalogHealth).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      })
    );
    fireEvent.click(first);
    fireEvent.click(screen.getByRole('link', { name: 'Catalog list' }));
    expect(screen.queryByRole('button', { name: 'Checking health…' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('link', { name: 'Team catalog' }));
    await act(async () => finish(listing));
    expect(await screen.findByRole('button', { name: 'Check health' })).toBeEnabled();
    expect(card('openai').queryByText('Key rejected')).not.toBeInTheDocument();
    expect(checkModelCatalogHealth).toHaveBeenCalledTimes(1);
  });

  test('uses fixed health failure text without displaying the underlying error', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(checkModelCatalogHealth).mockRejectedValueOnce(new Error('untrusted-provider-message'));
    await openPage();
    fireEvent.click(screen.getByRole('button', { name: 'Check health' }));
    expect(await screen.findByText('The catalog health check could not run. Try again.')).toBeInTheDocument();
    expect(document.body).not.toHaveTextContent('untrusted-provider-message');
  });

  test('shows each provider and the models it serves, without key badges or secure names', async () => {
    signInAs(OrgRole.Viewer, READ_ONLY);
    await openPage();

    expect(
      screen.getByText(
        'https://grafana.example/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123/modelcatalogs/team'
      )
    ).toBeInTheDocument();
    expect(card('anthropic').getByRole('heading', { name: 'Anthropic' })).toBeInTheDocument();
    expect(screen.queryByText('Key saved')).not.toBeInTheDocument();
    expect(card('anthropic').getByRole('listitem', { name: 'balanced' })).toBeInTheDocument();
    expect(card('anthropic').getByText('Balanced')).toBeInTheDocument();
    expect(card('anthropic').getByText('serves claude-sonnet-4-6')).toBeInTheDocument();
    expect(card('anthropic').getByText('Falls back to gpt-5 on openai')).toBeInTheDocument();
    expect(card('anthropic').getByText('Also requested as default')).toBeInTheDocument();
    expect(card('openai').getByRole('listitem', { name: 'gpt-5' })).toBeInTheDocument();
    expect(card('spare').getByText('spare')).toBeInTheDocument();
    expect(card('spare').getByText('No models yet.')).toBeInTheDocument();
    expect(document.body).not.toHaveTextContent('inline-');
  });

  test.each([
    ['a Viewer', OrgRole.Viewer, READ_ONLY, false, false],
    ['an Editor without the writer role', OrgRole.Editor, READ_ONLY, false, false],
    ['an Admin without the update action', OrgRole.Admin, [CatalogActions.Read, CatalogActions.Delete], false, true],
    ['an Editor holding the update action', OrgRole.Editor, [CatalogActions.Read, CatalogActions.Update], true, false],
  ])('offers changes to %s only with the actions', async (_, role, actions, update, remove) => {
    signInAs(role, actions);
    await openPage();

    expect(screen.queryByRole('button', { name: 'Connect a provider' }) !== null).toBe(update);
    expect(screen.queryByRole('textbox', { name: 'Add a model to anthropic' }) !== null).toBe(update);
    expect(screen.queryAllByRole('button', { name: 'Replace key' }).length > 0).toBe(update);
    expect(screen.queryByRole('button', { name: 'Remove gpt-5' }) !== null).toBe(update);
    expect(screen.queryByText('Read-only') === null).toBe(update);
    expect(screen.queryByRole('button', { name: 'Delete catalog' }) !== null).toBe(remove);
  });

  test('adds a provider model in one step, under its own ID', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    type(card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' }), 'claude-haiku-4-5');
    fireEvent.click(card('anthropic').getByRole('button', { name: 'Add model' }));

    expect(await card('anthropic').findByRole('listitem', { name: 'claude-haiku-4-5' })).toBeInTheDocument();
    const [catalog, spec, secure] = lastUpdate();
    expect(catalog).toBe(stored);
    expect(spec.models['claude-haiku-4-5']).toEqual({
      name: 'claude-haiku-4-5',
      primary: { provider: 'anthropic', model: 'claude-haiku-4-5' },
    });
    expect(secure).toEqual({});
    expect(card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' })).toHaveValue('');
  });

  test('shows a format error when the quick-add field is left and clears it as the value is fixed', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    const field = card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' });
    const formatError = /Applications request the model by this ID\./;

    type(field, 'bad id');
    expect(card('anthropic').queryByText(formatError)).not.toBeInTheDocument();
    fireEvent.blur(field);
    expect(card('anthropic').getByText(formatError)).toBeInTheDocument();
    type(field, 'good-id');
    expect(card('anthropic').queryByText(formatError)).not.toBeInTheDocument();

    type(field, '');
    fireEvent.blur(field);
    expect(card('anthropic').queryByText("Enter the provider's model ID.")).not.toBeInTheDocument();
    fireEvent.click(card('anthropic').getByRole('button', { name: 'Add model' }));
    expect(await card('anthropic').findByText("Enter the provider's model ID.")).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
  });

  test('clears the quick-add field and its errors after a model is added', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();
    const field = card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' });

    fireEvent.click(card('anthropic').getByRole('button', { name: 'Add model' }));
    expect(await card('anthropic').findByText("Enter the provider's model ID.")).toBeInTheDocument();
    type(field, 'claude-haiku-4-5');
    fireEvent.click(card('anthropic').getByRole('button', { name: 'Add model' }));

    expect(await card('anthropic').findByRole('listitem', { name: 'claude-haiku-4-5' })).toBeInTheDocument();
    expect(card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' })).toHaveValue('');
    expect(card('anthropic').queryByText("Enter the provider's model ID.")).not.toBeInTheDocument();
  });

  test('refuses to add a model under an ID the catalog has, without a request', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    type(card('anthropic').getByRole('combobox', { name: 'Add a model to anthropic' }), 'gpt-5');
    fireEvent.click(card('anthropic').getByRole('button', { name: 'Add model' }));

    expect(await card('anthropic').findByText(/already has a model with ID "gpt-5"/)).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
  });

  test('connects a provider named after its type, with its key as secure.create', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(screen.getByRole('button', { name: 'Connect a provider' }));
    fireEvent.click(dialog().getByRole('radio', { name: 'OpenAI' }));
    expect(dialog().getByRole('textbox', { name: /^Account name/ })).toHaveValue('openai-2');
    type(dialog().getByLabelText(/^API key/), TYPED_KEY);
    fireEvent.click(dialog().getByRole('button', { name: 'Connect' }));

    expect(await screen.findByRole('region', { name: 'openai-2' })).toBeInTheDocument();
    const [, spec, secure] = lastUpdate();
    expect(spec.providers).toEqual({ ...stored.spec.providers, 'openai-2': { type: 'openai', serveAllModels: true } });
    expect(spec.models).toEqual(stored.spec.models);
    expect(card('openai-2').getByRole('switch', { name: 'Serve every model' })).toBeChecked();
    expect(card('openai').getByRole('switch', { name: 'Serve every model' })).not.toBeChecked();
    expect(secure).toEqual({ 'openai-2': { create: TYPED_KEY } });
    expect(card('openai-2').getByRole('button', { name: 'Replace key' })).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(TYPED_KEY);
  });

  test('asks for no account name when the type is free', async () => {
    signInAs(OrgRole.Admin, ALL);
    jest.mocked(getModelCatalog).mockResolvedValue({
      ...stored,
      spec: { providers: { openai: { type: 'openai' } }, models: { 'gpt-5': stored.spec.models['gpt-5'] } },
    });
    renderPage();
    await screen.findByRole('listitem', { name: 'gpt-5' });

    fireEvent.click(screen.getByRole('button', { name: 'Connect a provider' }));
    expect(dialog().getByRole('radio', { name: 'Anthropic' })).toBeChecked();
    expect(dialog().queryByRole('textbox', { name: /^Account name/ })).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Connect' }));
    expect(await dialog().findByText('Enter the API key.')).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
  });

  test.each([
    [undefined, "Anthropic's native endpoint"],
    ['https://gateway.example/team', 'https://gateway.example/team'],
  ])('shows the destination %s and sends only the replacement key', async (baseURL, destination) => {
    const catalog = {
      ...stored,
      spec: { ...stored.spec, providers: { ...stored.spec.providers, anthropic: { type: 'anthropic', baseURL } } },
    };
    jest.mocked(getModelCatalog).mockResolvedValue(catalog);
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'Replace key' }));
    expect(dialog().getByText(`Use a key for ${destination}.`, { exact: false })).toBeInTheDocument();
    type(dialog().getByLabelText(/^New API key/), TYPED_KEY);
    fireEvent.click(dialog().getByRole('button', { name: 'Save key' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const [, spec, secure] = lastUpdate();
    expect(spec).toEqual(catalog.spec);
    expect(secure).toEqual({ anthropic: { create: TYPED_KEY } });
  });

  test('removes a provider with its key and models after confirming, but not one others fall back to', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    expect(
      card('openai').getByRole('button', { name: "openai can't be removed while balanced falls back to it" })
    ).toBeDisabled();
    fireEvent.click(card('anthropic').getByRole('button', { name: 'Remove anthropic' }));
    expect(screen.getByText(/its models are removed: balanced/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));

    await waitFor(() => expect(screen.queryByRole('region', { name: 'anthropic' })).not.toBeInTheDocument());
    const [, spec, secure] = lastUpdate();
    expect(spec).toEqual({
      providers: { openai: stored.spec.providers.openai, spare: stored.spec.providers.spare },
      models: { 'gpt-5': stored.spec.models['gpt-5'] },
    });
    expect(secure).toEqual({ anthropic: { remove: true } });
  });

  test('closes the key dialog if a pending removal deletes its provider', async () => {
    let finish!: (catalog: ModelCatalog) => void;
    jest.mocked(updateModelCatalog).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      })
    );
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('spare').getByRole('button', { name: 'Remove spare' }));
    fireEvent.click(dialog().getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(updateModelCatalog).toHaveBeenCalledTimes(1));
    fireEvent.click(card('spare').getByRole('button', { name: 'Replace key' }));
    expect(dialog().getByLabelText(/^New API key/)).toBeInTheDocument();

    const [catalog, spec, secure] = lastUpdate();
    await act(() => finish(updated(catalog, spec, secure)));
    expect(screen.queryByRole('region', { name: 'spare' })).not.toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByRole('listitem', { name: 'balanced' })).toBeInTheDocument();
  });

  test('renames a model and edits its details in the drawer, keeping fields the page does not edit', async () => {
    const withSkills = {
      ...stored,
      spec: {
        ...stored.spec,
        models: { ...stored.spec.models, balanced: { ...stored.spec.models.balanced, skills: ['x'] } },
      },
    } as ModelCatalog;
    jest.mocked(getModelCatalog).mockResolvedValue(withSkills);
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    type(dialog().getByRole('textbox', { name: /^Model ID/ }), 'general');
    type(dialog().getByRole('textbox', { name: /^Display name/ }), 'General');
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));

    expect(await screen.findByRole('listitem', { name: 'general' })).toBeInTheDocument();
    const models = lastUpdate()[1].models;
    expect(Object.keys(models).sort()).toEqual(['general', 'gpt-5']);
    expect(models.general).toEqual({ ...withSkills.spec.models.balanced, name: 'General' });
  });

  test('accepts a maximum-length alias in the model drawer', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('openai').getByRole('button', { name: 'gpt-5' }));
    const input = dialog().getByPlaceholderText('Add an alias and press Enter');
    expect(input).toHaveAttribute('maxlength', '320');
    const alias = 'a'.repeat(317) + '@+2';
    type(input, alias);
    fireEvent.keyDown(input, { key: 'Enter' });
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(lastUpdate()[1].models['gpt-5'].aliases).toEqual([alias]);
  });

  test('adds another model as a fallback in one click', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('openai').getByRole('button', { name: 'gpt-5' }));
    expect(dialog().getByRole('textbox', { name: /^Display name/ })).toHaveValue('');
    fireEvent.click(dialog().getByRole('button', { name: 'claude-sonnet-4-6 on anthropic' }));
    expect(dialog().queryByRole('button', { name: 'claude-sonnet-4-6 on anthropic' })).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(lastUpdate()[1].models['gpt-5']).toEqual({
      name: 'gpt-5',
      primary: { provider: 'openai', model: 'gpt-5' },
      fallback: [{ provider: 'anthropic', model: 'claude-sonnet-4-6' }],
    });
  });

  test('marks a missing model ID only on save, and clears it once filled', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('openai').getByRole('button', { name: 'gpt-5' }));
    const id = dialog().getByRole('textbox', { name: /^Model ID/ });
    type(id, '');
    fireEvent.blur(id);
    expect(dialog().queryByText('Enter a model ID.')).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));

    expect(await dialog().findByText('Enter a model ID.')).toBeInTheDocument();
    expect(updateModelCatalog).not.toHaveBeenCalled();
    type(id, 'gpt-5-chat');
    expect(dialog().queryByText('Enter a model ID.')).not.toBeInTheDocument();
  });

  test('shows a model ID format error when the field is left', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('openai').getByRole('button', { name: 'gpt-5' }));
    const id = dialog().getByRole('textbox', { name: /^Model ID/ });
    type(id, 'gpt 5');
    expect(dialog().queryByText(/Use up to 320 ASCII letters/)).not.toBeInTheDocument();
    fireEvent.blur(id);
    expect(dialog().getByText(/Use up to 320 ASCII letters/)).toBeInTheDocument();
  });

  test('removes the last model but disables removal of the last provider', async () => {
    const single = {
      ...stored,
      spec: {
        providers: { openai: stored.spec.providers.openai },
        models: { 'gpt-5': stored.spec.models['gpt-5'] },
      },
      secure: { openai: { name: 'inline-openai' } },
    };
    jest.mocked(getModelCatalog).mockResolvedValue(single);
    signInAs(OrgRole.Admin, ALL);
    renderPage();
    await screen.findByRole('listitem', { name: 'gpt-5' });

    fireEvent.click(card('openai').getByRole('button', { name: 'Remove gpt-5' }));
    fireEvent.click(dialog().getByRole('button', { name: 'Remove' }));
    expect(await card('openai').findByText('No models yet.')).toBeInTheDocument();
    expect(lastUpdate()).toEqual([single, { providers: single.spec.providers, models: {} }, {}]);
    expect(card('openai').queryByText('No key')).not.toBeInTheDocument();
    expect(card('openai').queryByText(SUCCESS_BADGES)).not.toBeInTheDocument();

    expect(
      card('openai').getByRole('button', { name: 'Delete the catalog to remove its last provider.' })
    ).toBeDisabled();
    expect(updateModelCatalog).toHaveBeenCalledTimes(1);
  });

  test('removes the provider of the last model without promoting its fallback', async () => {
    const lastModel = { ...stored, spec: { ...stored.spec, models: { balanced: stored.spec.models.balanced } } };
    jest.mocked(getModelCatalog).mockResolvedValue(lastModel);
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'Remove anthropic' }));
    expect(dialog().getByText(/its models are removed: balanced/)).toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(screen.queryByRole('region', { name: 'anthropic' })).not.toBeInTheDocument());
    expect(lastUpdate()).toEqual([
      lastModel,
      { providers: { openai: stored.spec.providers.openai, spare: stored.spec.providers.spare }, models: {} },
      { anthropic: { remove: true } },
    ]);
    expect(card('openai').queryByText('No key')).not.toBeInTheDocument();
  });

  test('shows a refused change as returned in its drawer and keeps the input', async () => {
    const message = 'Operation cannot be fulfilled on modelcatalogs "team": the object has been modified';
    jest.mocked(updateModelCatalog).mockRejectedValue({ status: 409, data: { kind: 'Status', message } });
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    type(dialog().getByRole('textbox', { name: /^Display name/ }), 'Stale');
    fireEvent.click(dialog().getByRole('button', { name: 'Save model' }));

    expect(await dialog().findByText(message)).toBeInTheDocument();
    expect(dialog().getByRole('textbox', { name: /^Display name/ })).toHaveValue('Stale');
  });

  test('shows a refused key as returned in its dialog without showing the key', async () => {
    jest.mocked(updateModelCatalog).mockRejectedValue({ status: 403, data: { message: 'forbidden: catalogwriter' } });
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'Replace key' }));
    type(dialog().getByLabelText(/^New API key/), TYPED_KEY);
    fireEvent.click(dialog().getByRole('button', { name: 'Save key' }));

    expect(await dialog().findByText('forbidden: catalogwriter')).toBeInTheDocument();
    expect(document.body).not.toHaveTextContent(TYPED_KEY);
  });

  test('shows a refused removal as returned on the page', async () => {
    jest.mocked(updateModelCatalog).mockRejectedValue({ status: 403, data: { message: 'forbidden: catalogwriter' } });
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(card('openai').getByRole('button', { name: 'Remove gpt-5' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));

    expect(await screen.findByText('forbidden: catalogwriter')).toBeInTheDocument();
    expect(screen.getByRole('listitem', { name: 'gpt-5' })).toBeInTheDocument();
  });

  test('shows a model read-only to readers', async () => {
    signInAs(OrgRole.Viewer, READ_ONLY);
    await openPage();

    fireEvent.click(card('anthropic').getByRole('button', { name: 'balanced' }));
    expect(dialog().getByRole('textbox', { name: /^Model ID/ })).toBeDisabled();
    expect(dialog().queryByRole('button', { name: 'Save model' })).not.toBeInTheDocument();
    fireEvent.click(dialog().getByRole('button', { name: 'Close' }));
  });

  test('deletes the catalog after confirming and returns to the list', async () => {
    signInAs(OrgRole.Admin, ALL);
    await openPage();

    fireEvent.click(screen.getByRole('button', { name: 'Delete catalog' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    expect(await screen.findByText('catalog list')).toBeInTheDocument();
    expect(deleteModelCatalog).toHaveBeenCalledWith('team');
  });

  test('requests nothing without the read action', () => {
    signInAs(OrgRole.Admin, []);
    renderPage();

    expect(screen.getByText("You can't view model catalogs")).toBeInTheDocument();
    expect(getModelCatalog).not.toHaveBeenCalled();
  });

  test('shows a failed load as returned', async () => {
    jest
      .mocked(getModelCatalog)
      .mockRejectedValue({ status: 404, data: { message: 'modelcatalogs "team" not found' } });
    signInAs(OrgRole.Viewer, READ_ONLY);
    renderPage();

    expect(await screen.findByText('modelcatalogs "team" not found')).toBeInTheDocument();
  });
});
