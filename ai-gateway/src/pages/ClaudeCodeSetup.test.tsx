import React from 'react';
import { config } from '@grafana/runtime';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { ClaudeCodeSetup } from './ClaudeCodeSetup';

const routePrefix = 'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default';
const selection = {
  catalogName: 'team',
  catalogURL: `${routePrefix}/modelcatalogs/team`,
  modelSelector: 'provider/model@v1+preview',
  hasInvokeAction: true,
  step: 'launch' as const,
};

const expectedCatalogLaunch = `(
  set +x &&
  unset ANTHROPIC_API_KEY ANTHROPIC_CUSTOM_HEADERS \\
    CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY \\
    CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD &&
  export ANTHROPIC_BASE_URL='${routePrefix}/modelcatalogs/team' &&
  export ANTHROPIC_AUTH_TOKEN="\${GRAFANA_SERVICE_ACCOUNT_TOKEN:?Load your approved Grafana token locally first}" &&
  unset GRAFANA_SERVICE_ACCOUNT_TOKEN &&
  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_ENABLE_TELEMETRY=0 \\
    CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=0 &&
  command claude --safe-mode
)`;

const expectedOverrideLaunch = expectedCatalogLaunch.replace(
  '  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC',
  `  export ANTHROPIC_MODEL='provider/model@v1+preview' &&
  export ANTHROPIC_DEFAULT_HAIKU_MODEL="$ANTHROPIC_MODEL" &&
  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`
);

const expectedAccess = `I need terminal access to use Claude Code with this saved AI Gateway catalog.
Grafana namespace: default
Catalog: team
Catalog URL: ${routePrefix}/modelcatalogs/team
Please grant my approved terminal identity only the access needed for this catalog and namespace: get on modelcatalogs and modelcatalogs/messages (invoke Messages). For an optional model override, I also need signed-in get access to modelcatalogs/config (model discovery). No catalog writes or provider keys.
Please confirm this deployment supports storing and decrypting provider keys for saved catalogs.
If access cannot be narrowed to this catalog, please disclose the effective scope and use an isolated pilot stack. Please confirm credential expiry and revocation; do not send a token in this request.`;

const launchButton = { name: 'Copy Claude Code launch' };
const accessButton = { name: 'Copy access request for your admin' };
const prompt = 'Reply with OK only. Do not use tools.';

function openDisclosure(summary: string) {
  const control = screen.getByText(summary, { selector: 'summary' });
  expect(control.closest('details')).not.toHaveAttribute('open');
  fireEvent.click(control);
  expect(control.closest('details')).toHaveAttribute('open');
}

async function copy(button: { name: string }) {
  await act(async () => fireEvent.click(screen.getByRole('button', button)));
}

describe('Claude Code setup preview', () => {
  const writeText = jest.fn().mockResolvedValue(undefined);
  const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  const originalNamespace = config.namespace;
  const originalAppURL = config.appUrl;

  beforeEach(() => {
    config.namespace = 'default';
    config.appUrl = 'https://grafana.example/nested/grafana/';
    writeText.mockReset().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  });

  afterEach(() => {
    config.namespace = originalNamespace;
    config.appUrl = originalAppURL;
    if (originalClipboard) {
      Object.defineProperty(navigator, 'clipboard', originalClipboard);
    } else {
      Reflect.deleteProperty(navigator, 'clipboard');
    }
  });

  test('copies the exact displayed launch and minimal access request, without accepting credentials', async () => {
    const { container } = render(
      <ClaudeCodeSetup {...selection} modelSelector={null} afterCheck={<p>Optional handoff</p>} />
    );
    expect(screen.getByText(/Not verified with stock Claude Code/)).toBeVisible();
    expect(screen.queryByText(prompt)).not.toBeInTheDocument();
    expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
    expect(screen.getByRole('button', accessButton)).not.toBeVisible();
    expect(container.querySelector('input, textarea')).not.toBeInTheDocument();
    const displayed = screen.getByTestId('claude-code-launch-command');
    expect(displayed).not.toBeVisible();
    await copy(launchButton);
    openDisclosure('Show command');
    expect(displayed).toBeVisible();
    expect(displayed.textContent).toBe(expectedCatalogLaunch);
    expect(displayed.textContent).not.toMatch(/ANTHROPIC_(MODEL|DEFAULT_HAIKU_MODEL)/);
    openDisclosure('Need a token?');
    await copy(accessButton);
    expect(writeText.mock.calls).toEqual([[expectedCatalogLaunch], [expectedAccess]]);
  });

  test('copies the updated catalog and exact model even without the signed-in Messages action', async () => {
    const { rerender } = render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    rerender(
      <ClaudeCodeSetup
        {...selection}
        catalogName="other"
        catalogURL={`${routePrefix}/modelcatalogs/other`}
        modelSelector="other team's $(model)!"
        hasInvokeAction={false}
      />
    );
    await copy(launchButton);
    openDisclosure('Need a token?');
    expect(screen.getByText(/Grafana checks your terminal token separately/)).toBeVisible();
    await copy(accessButton);
    expect(writeText.mock.calls).toEqual([
      [expectedOverrideLaunch],
      [
        expectedOverrideLaunch
          .replace('/modelcatalogs/team', '/modelcatalogs/other')
          .replace("'provider/model@v1+preview'", "'other team'\\''s $(model)!'"),
      ],
      [
        expectedAccess
          .replace('Catalog: team', 'Catalog: other')
          .replace('/modelcatalogs/team', '/modelcatalogs/other'),
      ],
    ]);
  });

  test('keeps the admin path, but holds launch and Check for a Cloud-style self-hosted namespace', async () => {
    config.namespace = 'stacks-12345';
    const catalogURL = selection.catalogURL.replace('/namespaces/default/', '/namespaces/stacks-12345/');
    const { rerender } = render(<ClaudeCodeSetup {...selection} catalogURL={catalogURL} modelSelector={null} />);
    expect(screen.getByText('Launch instructions are not available for this stack namespace')).toBeVisible();
    expect(screen.getByText(/Discovery doesn.t tell us if this deployment/)).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    openDisclosure('Need a token?');
    await copy(accessButton);
    expect(writeText).toHaveBeenCalledWith(
      expectedAccess.replace('namespace: default', 'namespace: stacks-12345').replace(selection.catalogURL, catalogURL)
    );
    rerender(
      <ClaudeCodeSetup
        {...selection}
        step="check"
        catalogURL={catalogURL}
        modelSelector={null}
        afterCheck={<p>Optional handoff</p>}
      />
    );
    expect(screen.queryByText(prompt)).not.toBeInTheDocument();
    expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
  });

  test('keeps the same admin request selectable when clipboard access is denied', async () => {
    writeText.mockRejectedValueOnce(new DOMException('Permission denied', 'NotAllowedError'));
    const { container } = render(<ClaudeCodeSetup {...selection} />);
    openDisclosure('Need a token?');
    await copy(accessButton);
    expect(writeText).toHaveBeenCalledWith(expectedAccess);
    expect(screen.getByText(/Could not copy/)).toBeVisible();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    const text = container.querySelector('details p:last-child');
    expect(text).toBeVisible();
    expect(text?.textContent).toBe(expectedAccess);
  });

  test('clears success and prevents duplicate attempts while retrying a clipboard write', async () => {
    render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    expect(screen.getByText('Copied to clipboard.')).toBeVisible();
    let rejectWrite!: (error: Error) => void;
    writeText.mockReturnValueOnce(
      new Promise<void>((_, reject) => {
        rejectWrite = reject;
      })
    );
    const button = screen.getByRole('button', launchButton);
    fireEvent.click(button);
    expect(button).toBeDisabled();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    fireEvent.click(button);
    expect(writeText).toHaveBeenCalledTimes(2);
    await act(async () => rejectWrite(new Error('Clipboard denied')));
    expect(button).toBeEnabled();
    expect(screen.getByText(/Could not copy/)).toBeVisible();
  });

  test('opens the exact launch command if clipboard access is unavailable', async () => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
    render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    expect(screen.getByText(/Could not copy/)).toBeVisible();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    const displayed = screen.getByTestId('claude-code-launch-command');
    expect(displayed).toBeVisible();
    expect(displayed.textContent).toBe(expectedOverrideLaunch);
  });

  test('resets old copy feedback when the catalog alone changes or the model override is removed', async () => {
    const { rerender } = render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    expect(screen.getByText('Copied to clipboard.')).toBeVisible();
    openDisclosure('Show command');
    const other = { ...selection, catalogName: 'other', catalogURL: `${routePrefix}/modelcatalogs/other` };
    rerender(<ClaudeCodeSetup {...other} />);
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    expect(screen.getByTestId('claude-code-launch-command')).not.toBeVisible();
    await copy(launchButton);
    rerender(<ClaudeCodeSetup {...other} modelSelector={null} />);
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    await copy(launchButton);
    expect(writeText.mock.calls).toEqual([
      [expectedOverrideLaunch],
      [expectedOverrideLaunch.replace('/modelcatalogs/team', '/modelcatalogs/other')],
      [expectedCatalogLaunch.replace('/modelcatalogs/team', '/modelcatalogs/other')],
    ]);
  });

  test('withholds output when Grafana is not on a secure destination', () => {
    config.appUrl = 'http://grafana.example/nested/grafana/';
    render(<ClaudeCodeSetup {...selection} catalogURL={selection.catalogURL.replace('https:', 'http:')} />);
    expect(screen.getByText('Use a secure Grafana URL')).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    expect(screen.queryByText('Need a token?')).not.toBeInTheDocument();
  });

  test.each([routePrefix, `${routePrefix}/modelcatalogs/other`, `${selection.catalogURL}/v1`])(
    'withholds all output when the supplied URL mismatches the Grafana selection: %s',
    (catalogURL) => {
      render(<ClaudeCodeSetup {...selection} catalogURL={catalogURL} />);
      expect(screen.getByText('The catalog URL does not match this Grafana selection')).toBeVisible();
      expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
      expect(screen.queryByText('Need a token?')).not.toBeInTheDocument();
    }
  );

  test('explains a Claude-reserved selector but keeps the access request', () => {
    render(<ClaudeCodeSetup {...selection} modelSelector="sonnet" />);
    expect(screen.getByText('Choose a different model ID or alias')).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    openDisclosure('Need a token?');
    expect(screen.getByRole('button', accessButton)).toBeVisible();
  });

  test.each([true, false])(
    'catalog-only Check shows manual guidance with signed-in invoke hint %s',
    (hasInvokeAction) => {
      render(
        <ClaudeCodeSetup
          {...selection}
          step="check"
          modelSelector={null}
          hasInvokeAction={hasInvokeAction}
          afterCheck={<p>Optional handoff</p>}
        />
      );
      expect(screen.getByText(prompt, { exact: true })).toBeVisible();
      expect(screen.getByText(/may incur charges/)).toBeVisible();
      expect(screen.queryByText('Need a token?')).not.toBeInTheDocument();
      expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
      expect(screen.getByText('401 — Token not accepted')).not.toBeVisible();
      openDisclosure('Troubleshoot, revoke access, or undo');
      for (const status of [401, 403, 404, 424]) {
        expect(screen.getByText(new RegExp(`^${status} —`))).toBeVisible();
      }
      expect(screen.getByText('/status', { exact: true })).toBeVisible();
      expect(screen.getByText(selection.catalogURL, { exact: true })).toBeVisible();
      expect(screen.getByText('ANTHROPIC_AUTH_TOKEN', { exact: true })).toBeVisible();
      expect(
        screen.getByText(/If they're correct, the catalog may not serve Claude's model.+open Override model/)
      ).toBeVisible();
      expect(screen.queryByText(/matches your override/)).not.toBeInTheDocument();
      if (hasInvokeAction) {
        expect(screen.getByText('Optional handoff')).toBeVisible();
      } else {
        expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
      }
      expect(screen.queryByText('Connected', { exact: true })).not.toBeInTheDocument();
    }
  );

  test('Check identifies the explicitly selected override when checking /status', () => {
    render(<ClaudeCodeSetup {...selection} step="check" />);
    openDisclosure('Troubleshoot, revoke access, or undo');
    expect(screen.getByText(selection.modelSelector, { exact: true })).toBeVisible();
  });
});
